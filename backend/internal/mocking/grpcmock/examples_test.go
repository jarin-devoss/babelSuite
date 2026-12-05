package grpcmock

import (
	"strings"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"github.com/babelsuite/babelsuite/internal/suites"
)

// A gRPC mock of the examples answers with the fields of its rpc's response message,
// and nothing else. The server refuses an answer with a field the message lacks, so a
// mistyped name in a mock is an error at run time; this finds it before a run does.
func TestTheExampleGRPCMocksAnswerOnlyWithTheirMessagesFields(t *testing.T) {
	workspace := suites.NewWorkspaceService()
	checked := 0
	for _, suite := range workspace.List() {
		definition, err := workspace.Get(suite.ID)
		if err != nil {
			t.Fatal(err)
		}
		index := Build(definition)
		for _, problem := range index.Problems() {
			t.Errorf("%s/%s cannot be served: %s", suite.ID, problem.Operation, problem.Reason)
		}
		for _, surface := range definition.APISurfaces {
			for _, operation := range surface.Operations {
				if !isGRPC(surface, operation) {
					continue
				}
				var entry method
				for _, candidate := range index.methods {
					if candidate.surface == surface.ID && candidate.operation == operation.ID {
						entry = candidate
					}
				}
				if entry.desc == nil {
					continue // reported above
				}
				content := ""
				for _, file := range definition.SourceFiles {
					if file.Path == operation.MockPath {
						content = file.Content
					}
				}
				if content == "" {
					t.Errorf("%s/%s: its answers file %s is not among the suite's files", suite.ID, operation.ID, operation.MockPath)
					continue
				}
				examples := cuecontext.New().CompileString(content).LookupPath(cue.ParsePath("examples"))
				iter, err := examples.Fields()
				if err != nil {
					t.Errorf("%s/%s: %v", suite.ID, operation.ID, err)
					continue
				}
				for iter.Next() {
					body := iter.Value().LookupPath(cue.ParsePath("responseSchema.body"))
					fields, err := body.Fields()
					if err != nil {
						continue // no struct body: nothing to name a field
					}
					for fields.Next() {
						name := strings.Trim(fields.Selector().String(), `"`)
						known := false
						for i := 0; i < entry.desc.Output().Fields().Len(); i++ {
							if entry.desc.Output().Fields().Get(i).JSONName() == name {
								known = true
							}
						}
						if !known {
							t.Errorf("%s/%s, example %s: the answer has the field %q, which %s does not", suite.ID, operation.ID, iter.Selector(), name, entry.desc.Output().FullName())
						}
					}
					checked++
				}
			}
		}
	}
	if checked < 2 {
		t.Fatalf("checked %d gRPC answers; the example suites' gRPC mocks were not found", checked)
	}
}
