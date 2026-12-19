package validator

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEvidenceCommand(t *testing.T) {
	cases := []struct {
		name       string
		command    []string
		wantArgs   []string
		wantGoJSON bool
	}{
		{
			name:       "inserts json flag for go test",
			command:    []string{"go", "test", "./..."},
			wantArgs:   []string{"go", "test", "-json", "./..."},
			wantGoJSON: true,
		},
		{
			name:       "preserves existing json flag",
			command:    []string{"go", "test", "-json", "./..."},
			wantArgs:   []string{"go", "test", "-json", "./..."},
			wantGoJSON: true,
		},
		{
			name:       "respects explicit json=false",
			command:    []string{"go", "test", "-json=false", "./..."},
			wantArgs:   []string{"go", "test", "-json=false", "./..."},
			wantGoJSON: false,
		},
		{
			name:       "inserts before -args separator",
			command:    []string{"go", "test", "./...", "-args", "-json=false"},
			wantArgs:   []string{"go", "test", "-json", "./...", "-args", "-json=false"},
			wantGoJSON: true,
		},
		{
			name:       "leaves non-go commands untouched",
			command:    []string{"mise", "run", "validate"},
			wantArgs:   []string{"mise", "run", "validate"},
			wantGoJSON: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotArgs, gotJSON := evidenceCommand(tc.command)
			assert.Equal(t, tc.wantArgs, gotArgs)
			assert.Equal(t, tc.wantGoJSON, gotJSON)
		})
	}
}

func TestReproductionPlan(t *testing.T) {
	cases := []struct {
		name     string
		command  []string
		wantBase []string
		wantRun  string
		wantOK   bool
	}{
		{
			name:     "strips count json and packages while preserving known flags",
			command:  []string{"go", "test", "-json", "-race", "-count=2", "-tags", "integration", "-run", "TestFoo", "./..."},
			wantBase: []string{"go", "test", "-json", "-count=1", "-race", "-tags", "integration"},
			wantRun:  "TestFoo",
			wantOK:   true,
		},
		{
			name:     "handles inline run flag",
			command:  []string{"go", "test", "-test.run=^TestBar$", "./pkg/..."},
			wantBase: []string{"go", "test", "-json", "-count=1"},
			wantRun:  "^TestBar$",
			wantOK:   true,
		},
		{
			name:    "rejects unknown flag",
			command: []string{"go", "test", "-unknown-flag", "./..."},
			wantOK:  false,
		},
		{
			name:    "rejects missing value for value flag",
			command: []string{"go", "test", "-tags"},
			wantOK:  false,
		},
		{
			name:    "rejects direct go file arguments",
			command: []string{"go", "test", "foo_test.go"},
			wantOK:  false,
		},
		{
			name:    "rejects non go test commands",
			command: []string{"make", "test"},
			wantOK:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, ok := reproductionPlan(tc.command)
			require.Equal(t, tc.wantOK, ok)
			if tc.wantOK {
				assert.Equal(t, tc.wantBase, plan.base)
				assert.Equal(t, tc.wantRun, plan.run)
			}
		})
	}
}

func TestValidPackageAndSelector(t *testing.T) {
	assert.True(t, validPackage("github.com/nnutter/tillit/internal/validator"))
	for _, bad := range []string{"", ".", "..", "all", "std", "cmd", "command-line-arguments", "-flag", "/abs/path", "pkg/...", "a b"} {
		assert.False(t, validPackage(bad), "expected %q to be invalid", bad)
	}

	assert.Equal(t, `^TestFoo$/^sub\(1\)\+2$`, selector("TestFoo/sub(1)+2"))
}

func TestReproduceResult(t *testing.T) {
	target := Failure{Package: "example.com/p", Test: "TestTarget"}

	reproduced := reproduceResult(target, []Failure{
		{Package: "example.com/p", Test: "TestOther", Output: "other"},
		{Package: "example.com/p", Test: "TestTarget", Output: "boom", OutputTruncated: true},
	}, Reproduction{})
	assert.Equal(t, "reproduced", reproduced.State)
	assert.Equal(t, "boom", reproduced.TestOutput)
	assert.True(t, reproduced.TestOutputTruncated)

	other := reproduceResult(target, []Failure{
		{Package: "example.com/p", Test: "TestOther", Output: "other"},
	}, Reproduction{})
	assert.Equal(t, "other_failure", other.State)
}
