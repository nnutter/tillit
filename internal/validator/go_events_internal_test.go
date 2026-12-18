package validator

import (
	json "encoding/json/v2"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func marshalEvents(t *testing.T, events ...goTestEvent) []byte {
	t.Helper()
	var buf strings.Builder
	for _, ev := range events {
		data, err := json.Marshal(ev)
		require.NoError(t, err)
		buf.Write(data)
		buf.WriteByte('\n')
	}
	return []byte(buf.String())
}

func TestGoEventsCollectsLeafFailuresAndSuppressesRedundantParents(t *testing.T) {
	stream := marshalEvents(t,
		goTestEvent{Action: "output", Package: "example.com/p", Test: "TestPass", Output: "passing log\n"},
		goTestEvent{Action: "pass", Package: "example.com/p", Test: "TestPass"},
		goTestEvent{Action: "output", Package: "example.com/p", Test: "TestParent", Output: "parent setup\n"},
		goTestEvent{Action: "output", Package: "example.com/p", Test: "TestParent/sub", Output: "sub failed\n", OutputType: "error"},
		goTestEvent{Action: "fail", Package: "example.com/p", Test: "TestParent/sub"},
		goTestEvent{Action: "fail", Package: "example.com/p", Test: "TestParent"},
		goTestEvent{Action: "fail", Package: "example.com/p"},
	)

	var parser goEvents
	_, err := parser.Write(stream)
	require.NoError(t, err)

	failures := parser.result()
	require.Len(t, failures, 1)
	assert.Equal(t, Failure{
		Kind:    "test",
		Package: "example.com/p",
		Test:    "TestParent/sub",
		Output:  "sub failed\n",
	}, failures[0])
}

func TestGoEventsKeepsParentWithOwnErrorAndBuildFailures(t *testing.T) {
	stream := marshalEvents(t,
		goTestEvent{Action: "output", Package: "example.com/p", Test: "TestParent", Output: "parent own error\n", OutputType: "error"},
		goTestEvent{Action: "output", Package: "example.com/p", Test: "TestParent/sub", Output: "sub failed\n", OutputType: "error"},
		goTestEvent{Action: "fail", Package: "example.com/p", Test: "TestParent/sub"},
		goTestEvent{Action: "fail", Package: "example.com/p", Test: "TestParent"},
		goTestEvent{Action: "build-output", ImportPath: "example.com/broken", Output: "syntax error\n"},
		goTestEvent{Action: "build-fail", ImportPath: "example.com/broken"},
		goTestEvent{Action: "fail", Package: "example.com/broken"},
	)

	var parser goEvents
	_, err := parser.Write(stream)
	require.NoError(t, err)

	failures := parser.result()
	require.Len(t, failures, 3)
	assert.Equal(t, "TestParent/sub", failures[0].Test)
	assert.Equal(t, "TestParent", failures[1].Test)
	assert.Equal(t, "build", failures[2].Kind)
	assert.Equal(t, "example.com/broken", failures[2].Package)
	assert.Equal(t, "syntax error\n", failures[2].Output)
}

func TestGoEventsReleasesPassingBudgetAndTruncatesLargeTestOutput(t *testing.T) {
	chunk := strings.Repeat("x", 40<<10)
	stream := marshalEvents(t,
		goTestEvent{Action: "output", Package: "example.com/p", Test: "TestPassed", Output: chunk},
		goTestEvent{Action: "pass", Package: "example.com/p", Test: "TestPassed"},
		goTestEvent{Action: "output", Package: "example.com/p", Test: "TestFailed", Output: chunk},
		goTestEvent{Action: "output", Package: "example.com/p", Test: "TestFailed", Output: chunk},
		goTestEvent{Action: "fail", Package: "example.com/p", Test: "TestFailed"},
	)

	var parser goEvents
	_, err := parser.Write(stream)
	require.NoError(t, err)

	failures := parser.result()
	require.Len(t, failures, 1)
	assert.Equal(t, "TestFailed", failures[0].Test)
	assert.True(t, failures[0].OutputTruncated)
	assert.Equal(t, chunk, failures[0].Output)
}

func TestGoEventsHandlesChunkedWritesAndTrailingLineWithoutNewline(t *testing.T) {
	line, err := json.Marshal(goTestEvent{Action: "fail", Package: "example.com/p", Test: "TestTail"})
	require.NoError(t, err)

	var parser goEvents
	mid := len(line) / 2
	_, err = parser.Write(line[:mid])
	require.NoError(t, err)
	_, err = parser.Write(line[mid:])
	require.NoError(t, err)

	failures := parser.result()
	require.Len(t, failures, 1)
	assert.Equal(t, "TestTail", failures[0].Test)
}
