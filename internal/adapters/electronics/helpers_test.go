package electronics

import (
	"testing"

	"github.com/apv022/crimson/internal/op"
)

func mustOp(t *testing.T, id string) op.Spec {
	t.Helper()
	o, ok := op.Get(id)
	if !ok {
		t.Fatalf("no operation %s", id)
	}
	return o.Spec()
}
