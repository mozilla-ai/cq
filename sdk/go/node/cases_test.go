package node_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// sharedCasesPath is the fixture both SDKs read,
// so a case added on one side is exercised by the other rather than only by the side that added it.
const sharedCasesPath = "../../testdata/node_addr_cases.json"

// addrCases holds the shared cases for the address parser and the connection rule.
type addrCases struct {
	AllowedWithoutOptIn []struct {
		Raw     string `json:"raw"`
		Allowed bool   `json:"allowed"`
	} `json:"allowed_without_opt_in"`

	Idempotent []string `json:"idempotent"`

	Loopback []string `json:"loopback"`

	Normalized []struct {
		Name string `json:"name"`
		Raw  string `json:"raw"`
		Want string `json:"want"`
	} `json:"normalized"`

	NotLoopback []string `json:"not_loopback"`

	Rejected []struct {
		Name string `json:"name"`
		Raw  string `json:"raw"`
	} `json:"rejected"`
}

// sharedCases reads the fixture.
//
// Every table is required to be non-empty,
// so a moved or renamed file fails here rather than passing as a run over zero cases.
func sharedCases(t *testing.T) addrCases {
	t.Helper()

	raw, err := os.ReadFile(sharedCasesPath)
	require.NoError(t, err)

	var cases addrCases
	require.NoError(t, json.Unmarshal(raw, &cases))

	require.NotEmpty(t, cases.AllowedWithoutOptIn)
	require.NotEmpty(t, cases.Idempotent)
	require.NotEmpty(t, cases.Loopback)
	require.NotEmpty(t, cases.Normalized)
	require.NotEmpty(t, cases.NotLoopback)
	require.NotEmpty(t, cases.Rejected)

	return cases
}
