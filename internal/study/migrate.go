package study

import (
	"sort"
	"sync"
)

// Migrator turns a file in an older format into a study. Solver adapters
// register one for each format they understand.
type Migrator struct {
	Name  string
	Match func(path string) bool
	// Convert returns nil when the file is not in the old format after all.
	Convert func(path string, data []byte) (*Study, error)
}

var (
	mmu       sync.RWMutex
	migrators []Migrator
)

// RegisterMigrator adds one.
func RegisterMigrator(m Migrator) {
	mmu.Lock()
	defer mmu.Unlock()
	migrators = append(migrators, m)
	sort.Slice(migrators, func(i, j int) bool { return migrators[i].Name < migrators[j].Name })
}

// Migrators lists them.
func Migrators() []Migrator {
	mmu.RLock()
	defer mmu.RUnlock()
	return append([]Migrator(nil), migrators...)
}
