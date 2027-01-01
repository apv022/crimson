package lab_test

import (
	"path/filepath"
	"testing"

	"github.com/apv022/crimson/internal/adapters/optest"
	"github.com/apv022/crimson/internal/examples"
	"github.com/apv022/crimson/internal/project"
)

// Every study of the model import example runs and passes its checks.
func TestExample(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "model-import")
	if err := examples.Copy("model-import", dir); err != nil {
		t.Fatal(err)
	}
	p, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	optest.Open(t, p).Studies()
}
