package env_test

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// sharedNamesPath is the fixture the Python SDK reads as well, so a variable added to one SDK is added to the other.
const sharedNamesPath = "../../testdata/env_names.json"

// sourcePath is the package's own source,
// read so that a constant added without a fixture entry fails here rather than drifting unnoticed.
const sourcePath = "env.go"

// declaredNames returns the value of every constant the package declares.
func declaredNames(t *testing.T) []string {
	t.Helper()

	parsed, err := parser.ParseFile(token.NewFileSet(), sourcePath, nil, 0)
	require.NoError(t, err)

	var names []string

	for _, decl := range parsed.Decls {
		group, isConst := decl.(*ast.GenDecl)
		if !isConst || group.Tok != token.CONST {
			continue
		}

		for _, spec := range group.Specs {
			value, isValue := spec.(*ast.ValueSpec)
			require.True(t, isValue)

			for _, expr := range value.Values {
				literal, isLiteral := expr.(*ast.BasicLit)
				require.True(t, isLiteral, "every constant is a string literal")

				unquoted, unquoteErr := strconv.Unquote(literal.Value)
				require.NoError(t, unquoteErr)

				names = append(names, unquoted)
			}
		}
	}

	slices.Sort(names)

	return names
}

// The package is the only place these names are written, so the fixture is what holds the two SDKs to the same set.
func TestNames_MatchTheSharedFixture(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile(sharedNamesPath)
	require.NoError(t, err)

	var fixture struct {
		Names []string `json:"names"`
	}
	require.NoError(t, json.Unmarshal(raw, &fixture))
	require.NotEmpty(t, fixture.Names, "the fixture names no variable")

	require.Equal(t, fixture.Names, declaredNames(t))
}
