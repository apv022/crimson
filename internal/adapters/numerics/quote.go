package numerics

import (
	"math"
	"strings"
)

var nan = math.NaN()

// quote writes s as an Octave single-quoted string, where only the quote
// itself is special.
func quote(s string) string {
	return "'" + strings.NewReplacer("'", "''", "\n", " ", "\r", " ").Replace(s) + "'"
}
