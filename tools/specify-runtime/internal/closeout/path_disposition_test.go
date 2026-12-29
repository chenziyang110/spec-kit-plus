package closeout

import (
	"slices"
	"testing"

	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/changes"
	changemodel "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/changes/model"
)

func TestUnknownPathDispositionsRequireCoverageForDestructiveOperations(t *testing.T) {
	for _, operation := range []changemodel.Operation{changemodel.OperationAdd, changemodel.OperationModify, changemodel.OperationDelete, changemodel.OperationRename} {
		t.Run(string(operation), func(t *testing.T) {
			dispositions := unknownPathDispositions([]changes.Change{{
				PathChange: changemodel.PathChange{Path: "src/missing.go", Operation: operation},
			}})
			if len(dispositions) != 1 {
				t.Fatalf("dispositions = %#v", dispositions)
			}
			wantAdoptable := operation == changemodel.OperationAdd || operation == changemodel.OperationModify
			if slices.Contains(dispositions[0].AllowedDispositions, "adoptable") != wantAdoptable || !slices.Contains(dispositions[0].AllowedDispositions, "review_only") {
				t.Fatalf("unexpected allowed dispositions for %s: %#v", operation, dispositions[0])
			}
		})
	}
}
