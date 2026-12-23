package transcript

import (
	"slices"
	"strings"
	"testing"
)

func TestReadWork(t *testing.T) {
	w, err := ReadWork(strings.NewReader(`{"type":"assistant","message":{"content":[{"type":"text","text":"first"},{"type":"tool_use","name":"Edit","input":{"file_path":"/a/x.go"}}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Write","input":{"file_path":"/b/y.go"}},{"type":"tool_use","name":"Read","input":{"file_path":"/b/read.go"}}]}}
not JSON
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Edit","input":{"file_path":"/a/x.go"}},{"type":"tool_use","name":"Edit","input":{"file_path":7}}]}}
{"type":"user","message":{"content":"question"}}
{"type":"assistant","message":{"content":[{"type":"text","text":"last"}]}}
{"type":"assistant","isSidechain":true,"message":{"content":[{"type":"text","text":"subagent"},{"type":"tool_use","name":"Write","input":{"file_path":"/b/z.go"}}]}}
{"type":"assistant","message":{"content":[{"type":"text","text":"not finished"`))
	if err != nil || w.LastAnswer != "last" || !slices.Equal(w.Files, []string{"x.go", "y.go", "z.go"}) {
		t.Errorf("got %+v, %v", w, err)
	}
}
