package cq

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	cqschema "github.com/mozilla-ai/cq/schema"

	"github.com/mozilla-ai/cq/sdk/go/discovery"
	"github.com/mozilla-ai/cq/sdk/go/node"
)

// Client-level defaults and bounds for query parameters and new knowledge units.
const (
	// defaultQueryLimit is used when QueryParams.Limit is unset or invalid.
	defaultQueryLimit = 5

	// defaultRecentLimit controls how many recent units Status returns.
	defaultRecentLimit = 5

	// maxClientQueryLimit caps QueryParams.Limit to bound local/remote fan-out.
	maxClientQueryLimit = 50

	// defaultKnowledgeUnitVersion is the schema version assigned to new units.
	defaultKnowledgeUnitVersion = 1

	// defaultEvidenceConfidence is the starting confidence for a new unit.
	defaultEvidenceConfidence = 0.5

	// defaultEvidenceConfirmations is the starting confirmation count for a new unit.
	defaultEvidenceConfirmations = 1
)

// Client provides access to the cq knowledge store.
// Create one with NewClient and close it when done.
type Client struct {
	store   Store
	remote  *remoteClient
	timeout time.Duration
	logger  *slog.Logger

	// probe is the HTTP client the discovery resolver uses, or nil in local-only mode.
	// The resolver treats it as supplied by its caller, so this client is the one that closes it.
	probe *http.Client
}

// NewClient creates a new cq client.
// It reads CQ_ADDR, CQ_API_KEY, and CQ_LOCAL_DB_PATH from the environment.
// Options override environment variables.
// If no remote address is configured, the client operates in local-only mode.
func NewClient(opts ...ClientOption) (*Client, error) {
	cfg, err := resolveConfig(opts...)
	if err != nil {
		return nil, err
	}

	logger := cfg.logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	c := &Client{timeout: cfg.timeout, logger: logger}
	if cfg.addr != "" {
		c.probe = newPolicyClient(cfg.connection, cfg.timeout)
		resolverOpts := []discovery.Option{
			discovery.WithLogger(logger),
			// The document names where a credential is sent, so a redirect while fetching it is judged by the same rule.
			discovery.WithConnectionPolicy(cfg.connection),
			discovery.WithHTTPClient(c.probe),
		}
		if cacheDir, dirErr := discovery.DefaultCacheDir(); dirErr == nil {
			resolverOpts = append(resolverOpts, discovery.WithCacheDir(cacheDir))
		}
		resolver, err := discovery.New(resolverOpts...)
		if err != nil {
			return nil, fmt.Errorf("init discovery resolver: %w", err)
		}
		c.remote = newRemoteClient(remoteConfig{
			addr:       cfg.addr,
			apiKey:     cfg.apiKey,
			connection: cfg.connection,
			resolver:   resolver,
			timeout:    cfg.timeout,
		})
	}

	// NOTE: The store is opened last. An error after it would leave an open database no caller can close.
	c.store, err = selectStore(cfg)
	if err != nil {
		return nil, fmt.Errorf("opening local store: %w", err)
	}

	return c, nil
}

// Close releases all resources held by the client, including the idle connections to the remote.
func (c *Client) Close() error {
	if c.remote != nil {
		c.remote.httpClient.CloseIdleConnections()
	}
	if c.probe != nil {
		c.probe.CloseIdleConnections()
	}

	return c.store.Close()
}

// HasRemote reports whether the client is configured with a remote API.
func (c *Client) HasRemote() bool {
	return c.remote != nil
}

// Confirm boosts the confidence of a knowledge unit.
// Routes to local store or remote API based on the unit's tier.
func (c *Client) Confirm(ctx context.Context, ku KnowledgeUnit) (KnowledgeUnit, error) {
	ctx, cancel := c.operationContext(ctx)
	defer cancel()

	select {
	case <-ctx.Done():
		return KnowledgeUnit{}, ctx.Err()
	default:
	}

	if !ku.Tier.IsRemote() {
		stored, err := c.store.Unit(ctx, ku.ID)
		if err != nil {
			return KnowledgeUnit{}, fmt.Errorf("reading knowledge unit: %w", err)
		}

		if stored == nil {
			return KnowledgeUnit{}, fmt.Errorf("%w: %s", ErrNotFound, ku.ID)
		}

		updated := applyConfirmation(*stored)
		if err := c.store.Update(ctx, updated); err != nil {
			return KnowledgeUnit{}, fmt.Errorf("updating knowledge unit: %w", err)
		}

		return updated, nil
	}

	if c.remote == nil {
		return KnowledgeUnit{}, fmt.Errorf("%w: %s", ErrNotFound, ku.ID)
	}

	result, err := c.remote.confirm(ctx, ku.ID)
	if err != nil {
		return KnowledgeUnit{}, fmt.Errorf("remote confirm failed: %w", err)
	}

	return result, nil
}

// Drain pushes all locally-stored knowledge units to the remote API.
// Successfully pushed units are deleted from local storage.
func (c *Client) Drain(ctx context.Context) (DrainResult, error) {
	ctx, cancel := c.operationContext(ctx)
	defer cancel()

	select {
	case <-ctx.Done():
		return DrainResult{}, ctx.Err()
	default:
	}

	if c.remote == nil {
		return DrainResult{}, fmt.Errorf("no remote API configured")
	}

	units, err := c.store.All(ctx)
	if err != nil {
		return DrainResult{}, fmt.Errorf("reading local units: %w", err)
	}

	var result DrainResult

	for _, ku := range units {
		if err := ctx.Err(); err != nil {
			result.Warnings = append(result.Warnings, err)
			break
		}

		if ku.Tier != Local {
			continue
		}

		_, err := c.remote.propose(ctx, ku)
		if errors.Is(err, node.ErrInsecureConnection) {
			return result, err
		}

		if err != nil {
			result.Warnings = append(result.Warnings, fmt.Errorf("pushing %s: %w", ku.ID, err))

			continue
		}

		if err := c.store.Delete(ctx, ku.ID); err != nil {
			result.Warnings = append(result.Warnings, fmt.Errorf("deleting local %s: %w", ku.ID, err))

			continue
		}

		result.Pushed++
	}

	return result, nil
}

// DrainableCount returns the number of local units that Drain would push.
func (c *Client) DrainableCount(ctx context.Context) (int, error) {
	ctx, cancel := c.operationContext(ctx)
	defer cancel()

	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	default:
	}

	units, err := c.store.All(ctx)
	if err != nil {
		return 0, fmt.Errorf("reading local units: %w", err)
	}

	var count int
	for _, ku := range units {
		if ku.Tier == Local {
			count++
		}
	}

	return count, nil
}

// Flag marks a knowledge unit as problematic and reduces its confidence.
// Routes to local store or remote API based on the unit's tier.
// When reason is Duplicate, WithDuplicateOf must be provided.
func (c *Client) Flag(
	ctx context.Context,
	ku KnowledgeUnit,
	reason FlagReason,
	opts ...FlagOption,
) (KnowledgeUnit, error) {
	ctx, cancel := c.operationContext(ctx)
	defer cancel()

	select {
	case <-ctx.Done():
		return KnowledgeUnit{}, ctx.Err()
	default:
	}

	cfg := resolveFlagConfig(opts)

	if err := validateLength("flag detail", cfg.detail, cqschema.FlagDetailMaxLength()); err != nil {
		return KnowledgeUnit{}, err
	}

	if reason == Duplicate && cfg.duplicateOf == "" {
		return KnowledgeUnit{}, fmt.Errorf("duplicate requires WithDuplicateOf option")
	}

	if cfg.duplicateOf != "" {
		if err := ValidateID(cfg.duplicateOf); err != nil {
			return KnowledgeUnit{}, fmt.Errorf("invalid duplicate_of: %w", err)
		}
	}

	if !ku.Tier.IsRemote() {
		stored, err := c.store.Unit(ctx, ku.ID)
		if err != nil {
			return KnowledgeUnit{}, fmt.Errorf("reading knowledge unit: %w", err)
		}

		if stored == nil {
			return KnowledgeUnit{}, fmt.Errorf("%w: %s", ErrNotFound, ku.ID)
		}

		updated := applyFlag(*stored, reason, cfg)
		if err := c.store.Update(ctx, updated); err != nil {
			return KnowledgeUnit{}, fmt.Errorf("updating knowledge unit: %w", err)
		}

		return updated, nil
	}

	if c.remote == nil {
		return KnowledgeUnit{}, fmt.Errorf("%w: %s", ErrNotFound, ku.ID)
	}

	result, err := c.remote.flag(ctx, ku.ID, reason, cfg)
	if err != nil {
		return KnowledgeUnit{}, fmt.Errorf("remote flag failed: %w", err)
	}

	return result, nil
}

// List returns the caller's own knowledge units, each carrying the review state the remote holds for it.
//
// NOTE: review state exists only on a remote, so a client configured
// without one has nothing to list and returns an error.
func (c *Client) List(ctx context.Context, params ListParams) (ListResult, error) {
	ctx, cancel := c.operationContext(ctx)
	defer cancel()

	select {
	case <-ctx.Done():
		return ListResult{}, ctx.Err()
	default:
	}

	if c.remote == nil {
		return ListResult{}, fmt.Errorf("no remote API configured")
	}

	result, err := c.remote.list(ctx, params)
	if err != nil {
		return ListResult{}, fmt.Errorf("listing own units: %w", err)
	}

	return result, nil
}

// Propose creates a new knowledge unit.
// When a remote API is configured and reachable, the unit is sent to the
// remote only and returned with no error. The remote is the source of
// truth for server-assigned fields; in particular, Tier is promoted to
// Private and CreatedBy is overwritten with the authenticated caller.
// If the remote is unreachable (transport/5xx) or rejects the request
// with an auth error (401/403), the unit is stored locally with Tier
// Local and a *FallbackError is returned carrying the local unit and
// the underlying cause; the unit will drain on the next successful
// connection. Other 4xx errors (400, 409, 422) are returned as
// *RemoteError with nothing stored — the data is the problem, not
// connectivity. With no remote configured, always stores locally with
// no error.
func (c *Client) Propose(ctx context.Context, params ProposeParams) (KnowledgeUnit, error) {
	ctx, cancel := c.operationContext(ctx)
	defer cancel()

	select {
	case <-ctx.Done():
		return KnowledgeUnit{}, ctx.Err()
	default:
	}

	if err := ValidateExtensionKeys(params.Extensions); err != nil {
		return KnowledgeUnit{}, err
	}

	if err := validateProposeParams(params); err != nil {
		return KnowledgeUnit{}, err
	}

	ku := KnowledgeUnit{
		ID:      GenerateID(),
		Version: defaultKnowledgeUnitVersion,
		Domains: params.Domains,
		Insight: Insight{
			Summary: params.Summary,
			Detail:  params.Detail,
			Action:  params.Action,
		},
		Context: Context{
			Languages:  params.Languages,
			Frameworks: params.Frameworks,
			Pattern:    params.Pattern,
		},
		Evidence: Evidence{
			Confidence:    defaultEvidenceConfidence,
			Confirmations: defaultEvidenceConfirmations,
		},
		Tier:       Local,
		CreatedBy:  params.CreatedBy,
		Extensions: params.Extensions,
	}

	var remoteErr error

	if c.remote != nil {
		result, err := c.remote.propose(ctx, ku)
		if err == nil {
			return result, nil
		}

		var re *RemoteError
		isAuthReject := errors.As(err, &re) &&
			(re.StatusCode == http.StatusUnauthorized || re.StatusCode == http.StatusForbidden)
		if !isAuthReject && !errors.Is(err, errUnreachable) {
			return KnowledgeUnit{}, err
		}
		remoteErr = err
	}

	now := time.Now()
	ku.Evidence.FirstObserved = &now
	ku.Evidence.LastConfirmed = &now

	if err := c.store.Insert(ctx, ku); err != nil {
		insertErr := fmt.Errorf("inserting knowledge unit: %w", err)
		if remoteErr != nil {
			return KnowledgeUnit{}, fmt.Errorf(
				"fallback insert after remote failure: %w",
				errors.Join(remoteErr, insertErr),
			)
		}
		return KnowledgeUnit{}, insertErr
	}

	if remoteErr != nil {
		return ku, &FallbackError{LocalUnit: ku, Err: remoteErr}
	}
	return ku, nil
}

// Query searches for knowledge units matching the given domain tags.
// When a remote API is configured, results from both local and remote are
// merged, deduplicated by ID (local wins), and truncated to the limit.
func (c *Client) Query(ctx context.Context, params QueryParams) (QueryResult, error) {
	ctx, cancel := c.operationContext(ctx)
	defer cancel()

	select {
	case <-ctx.Done():
		return QueryResult{}, ctx.Err()
	default:
	}

	limit := params.Limit
	if limit <= 0 {
		limit = defaultQueryLimit
	}

	if limit > maxClientQueryLimit {
		limit = maxClientQueryLimit
	}

	storeParams := params
	storeParams.Limit = limit

	storeResult, err := c.store.Query(ctx, storeParams)
	if err != nil {
		return QueryResult{}, fmt.Errorf("querying store: %w", err)
	}

	localResults := storeResult.KUs

	if c.remote == nil {
		return QueryResult{
			Units:    localResults,
			Source:   SourceLocal,
			Warnings: storeResult.Warnings,
		}, nil
	}

	remoteResults, remoteErr := c.remote.query(ctx, storeParams)
	if errors.Is(remoteErr, node.ErrInsecureConnection) {
		return QueryResult{}, remoteErr
	}

	warnings := storeResult.Warnings
	if remoteErr != nil {
		warnings = append(warnings, remoteErr)
	}

	return QueryResult{
		Units:    mergeResults(localResults, remoteResults, limit),
		Source:   SourceRemote,
		Warnings: warnings,
	}, nil
}

// Revoke withdraws a knowledge unit on behalf of its author.
//
// A remote unit moves to the revoked review state on the remote API. A
// local unit has never been reviewed, so there is no state to record and the
// unit is deleted from the local store instead.
//
// NOTE: deleting a local unit is not reversible. Callers that need the unit
// preserved should drain before revoking.
//
// NOTE: revoking a remote unit that is already revoked is not uniformly
// idempotent. An individual author receives the unit unchanged, while an
// author in an organization receives an error, because withdrawal there is
// limited to a pending or approved unit. A caller that retries must tolerate
// both outcomes.
func (c *Client) Revoke(ctx context.Context, ku KnowledgeUnit) (KnowledgeUnit, error) {
	if err := ValidateID(ku.ID); err != nil {
		return KnowledgeUnit{}, err
	}

	ctx, cancel := c.operationContext(ctx)
	defer cancel()

	select {
	case <-ctx.Done():
		return KnowledgeUnit{}, ctx.Err()
	default:
	}

	if !ku.Tier.IsRemote() {
		stored, err := c.store.Unit(ctx, ku.ID)
		if err != nil {
			return KnowledgeUnit{}, fmt.Errorf("reading knowledge unit: %w", err)
		}

		if stored == nil {
			return KnowledgeUnit{}, fmt.Errorf("%w: %s", ErrNotFound, ku.ID)
		}

		if err := c.store.Delete(ctx, ku.ID); err != nil {
			return KnowledgeUnit{}, fmt.Errorf("deleting knowledge unit: %w", err)
		}

		return *stored, nil
	}

	if c.remote == nil {
		return KnowledgeUnit{}, fmt.Errorf("%w: %s", ErrNotFound, ku.ID)
	}

	result, err := c.remote.revoke(ctx, ku.ID)
	if err != nil {
		return KnowledgeUnit{}, fmt.Errorf("remote revoke failed: %w", err)
	}

	return result, nil
}

// Status returns aggregated statistics about the knowledge store.
// When a remote API is configured and reachable, tier counts include
// both local and remote breakdowns. If the remote stats request fails,
// only local counts are returned, the failure is logged at warn level,
// and a non-fatal entry is added to StoreStats.Warnings so callers can
// distinguish an unreachable remote from a genuinely empty store.
// A remote tier this SDK does not recognize is skipped, logged at warn
// level, and recorded in StoreStats.Warnings, so its count is dropped
// from the totals rather than carried as an unknown key.
//
// ConfidenceDistribution sums the local buckets with the remote's reported
// buckets (the caller's private/org units), so it covers everything except
// the public commons. A remote bucket label this SDK does not recognize is
// skipped, logged, and recorded in StoreStats.Warnings.
func (c *Client) Status(ctx context.Context) (StoreStats, error) {
	ctx, cancel := c.operationContext(ctx)
	defer cancel()

	select {
	case <-ctx.Done():
		return StoreStats{}, ctx.Err()
	default:
	}

	stats, err := c.store.Stats(ctx, defaultRecentLimit)
	if err != nil {
		return StoreStats{}, fmt.Errorf("reading store stats: %w", err)
	}

	select {
	case <-ctx.Done():
		return StoreStats{}, ctx.Err()
	default:
	}

	stats.TierCounts = map[Tier]int{Local: stats.TotalCount}

	if c.remote != nil {
		remote, err := c.remote.stats(ctx)
		if errors.Is(err, node.ErrInsecureConnection) {
			return StoreStats{}, err
		}

		if err != nil {
			// Surface the failure rather than silently reporting local-only
			// counts that look identical to a genuinely empty store. Log to
			// the client's logger (stderr, safe for the MCP stdout channel)
			// and carry a warning to the caller.
			c.logger.Warn("status: remote stats unavailable", "err", err)
			stats.Warnings = append(stats.Warnings, fmt.Errorf("remote stats unavailable: %w", err))
		} else {
			for tier, count := range remote.TierCounts {
				if !tier.Valid() {
					// A tier this SDK does not recognize (e.g. a newer server).
					// Skip it rather than carry an unknown key. Log and surface
					// a warning so the dropped count stays visible to callers
					// even when the client logger is silenced.
					c.logger.Warn("status: ignoring unknown tier in remote stats", "tier", tier)
					stats.Warnings = append(stats.Warnings, fmt.Errorf("ignoring unknown remote stats tier %s", tier))

					continue
				}
				// The remote store should never report a "local" tier, but guard
				// against it to prevent overwriting the local count we already set.
				if tier == Local {
					continue
				}
				stats.TierCounts[tier] = count
				stats.TotalCount += count
			}
			for domain, count := range remote.DomainCounts {
				stats.DomainCounts[domain] += count
			}
			for label, count := range remote.ConfidenceDistribution {
				if _, ok := confidenceBuckets[label]; !ok {
					// A bucket label this SDK does not recognize (e.g. a newer
					// server). Skip it rather than carry an unknown key. Log and
					// surface a warning so the dropped count stays visible to
					// callers even when the client logger is silenced.
					c.logger.Warn("status: ignoring unknown confidence bucket in remote stats", "bucket", label)
					stats.Warnings = append(
						stats.Warnings,
						fmt.Errorf("ignoring unknown remote confidence bucket %s", label),
					)

					continue
				}
				stats.ConfidenceDistribution[label] += count
			}
		}
	}

	return stats, nil
}

// operationContext bounds an operation by the client timeout. The returned
// context expires at the sooner of the caller's deadline and c.timeout, so
// c.timeout is an upper bound, never an extension. A non-positive c.timeout
// imposes no client-side cap.
// NOTE: ctx must be non-nil.
func (c *Client) operationContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if c.timeout <= 0 {
		return ctx, func() {}
	}

	return context.WithTimeout(ctx, c.timeout)
}

// mergeResults deduplicates local and remote results by ID (local wins)
// and truncates to the limit.
func mergeResults(local []KnowledgeUnit, remote []KnowledgeUnit, limit int) []KnowledgeUnit {
	seen := make(map[string]struct{}, len(local))
	merged := make([]KnowledgeUnit, 0, len(local)+len(remote))

	for _, u := range local {
		seen[u.ID] = struct{}{}
		merged = append(merged, u)
	}

	for _, u := range remote {
		if _, ok := seen[u.ID]; !ok {
			merged = append(merged, u)
		}
	}

	if len(merged) > limit {
		merged = merged[:limit]
	}

	return merged
}

// selectStore resolves the local Store per configured precedence:
// an explicit injected store, then CQ_LOCAL_DATABASE_URL, then the
// local database path (CQ_LOCAL_DB_PATH/WithLocalDBPath or the XDG default).
func selectStore(cfg *clientConfig) (Store, error) {
	if cfg.store != nil {
		return cfg.store, nil
	}

	if cfg.localDBURL != "" {
		return StoreFromURL(cfg.localDBURL)
	}

	return newSQLiteStore(cfg.localDBPath)
}
