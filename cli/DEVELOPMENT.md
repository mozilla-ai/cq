# Development

{% hint style="info" icon="tag" %}
Version: v0.21.0
{% endhint %}

## Requirements

See [Prerequisites](../DEVELOPMENT.md#prerequisites) for the Go version and the pinned toolchain.

## Initial Setup

```bash
git clone https://github.com/mozilla-ai/cq.git
cd cq/cli
go mod download
```

The CLI depends on the Go SDK via a `replace` directive in `go.mod`,
so the SDK must be present at `../sdk/go/`. The canonical prompts must
also be synced before building:

```bash
cd ../sdk/go && make sync-prompts
```

## Common Tasks

```bash
make test      # Lint + test.
make build     # Build the cq binary.
make lint      # Run golangci-lint, license and NOTICE checks.
make install   # Copy binary to /usr/local/bin.
make clean     # Remove build artifacts.
make help      # Show all available targets.
```
