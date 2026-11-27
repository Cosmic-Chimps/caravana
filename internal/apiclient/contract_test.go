package apiclient_test

import (
	"testing"

	"github.com/cosmic-chimps/caravana/internal/apiclient"
	"github.com/cosmic-chimps/caravana/internal/apiclient/apitest"
)

// TestOperationsAreInTheContract: each operation this package offers is in the
// contract, with that ID, method and path.
func TestOperationsAreInTheContract(t *testing.T) {
	c := apitest.LoadContract(t)
	for _, op := range apiclient.AllOperations {
		item := c.Doc.Paths.Value(op.Path)
		if item == nil {
			t.Errorf("%s: path %s is not in api/openapi.yaml", op.ID, op.Path)
			continue
		}
		got := item.GetOperation(op.Method)
		if got == nil {
			t.Errorf("%s: %s %s is not in api/openapi.yaml", op.ID, op.Method, op.Path)
			continue
		}
		if got.OperationID != op.ID {
			t.Errorf("%s %s is operation %q in the contract, not %q", op.Method, op.Path, got.OperationID, op.ID)
		}
	}
}
