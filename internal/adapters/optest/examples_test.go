package optest_test

import (
	"path/filepath"
	"testing"

	_ "github.com/apv022/crimson/internal/adapters/analysis"
	_ "github.com/apv022/crimson/internal/adapters/numerics"
	"github.com/apv022/crimson/internal/adapters/optest"
	"github.com/apv022/crimson/internal/examples"
	"github.com/apv022/crimson/internal/project"
)

// Every study of the numerics examples runs and passes its checks.
func TestExamples(t *testing.T) {
	for _, id := range []string{"linear-system", "curve-fit"} {
		t.Run(id, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), id)
			if err := examples.Copy(id, dir); err != nil {
				t.Fatal(err)
			}
			p, err := project.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			optest.Open(t, p).Studies()
		})
	}
}
