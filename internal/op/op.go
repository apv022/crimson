// Package op defines what a solver adapter is: an Operation with typed
// parameters, declared tool needs and risk, that runs in a fresh working
// folder and returns a Result. Adapters register operations from init.
package op

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/apv022/crimson/internal/schema"
)

// Risk says what running an operation can do beyond computing.
type Risk string

// Risk levels. Agents need the owner's approval for Code and Hardware.
const (
	Safe     Risk = ""         // computes from data; inputs cannot run code
	Code     Risk = "code"     // runs user-supplied code or input that can run code
	Hardware Risk = "hardware" // touches a physical device
)

// MetricDoc documents a metric an operation reports.
type MetricDoc struct {
	Name        string `json:"name"`
	Unit        string `json:"unit,omitempty"`
	Description string `json:"description"`
}

// Spec describes an operation.
type Spec struct {
	ID          string         `json:"id"`     // "circuit.ac"
	Domain      string         `json:"domain"` // "electronics"
	Title       string         `json:"title"`
	Summary     string         `json:"summary"`
	Params      *schema.Schema `json:"params"`
	Risk        Risk           `json:"risk,omitempty"`
	Needs       []string       `json:"needs,omitempty"` // tool ids, "python:numpy,scipy"
	Metrics     []MetricDoc    `json:"metrics,omitempty"`
	Assumptions []string       `json:"assumptions,omitempty"`
	Timeout     time.Duration  `json:"-"`
}

// Operation is one solver workflow.
type Operation interface {
	Spec() Spec
	Run(ctx context.Context, env *Env) (*Result, error)
}

// Linker is an operation whose input files name further files, such as a
// model that names its meshes. Linked returns their project-relative paths, so
// that they are copied, hashed and covered by approvals like any input. read
// reads a project file and refuses paths that leave the project. It must not
// run anything.
type Linker interface {
	Linked(read func(path string) ([]byte, error), params map[string]any) ([]string, error)
}

// Linked returns the further inputs of o, or nil.
func Linked(o Operation, read func(path string) ([]byte, error), params map[string]any) ([]string, error) {
	l, ok := o.(Linker)
	if !ok {
		return nil, nil
	}
	return l.Linked(read, params)
}

// Func adapts a function to Operation.
type Func struct {
	S Spec
	F func(ctx context.Context, env *Env) (*Result, error)
	L func(read func(path string) ([]byte, error), params map[string]any) ([]string, error) // optional, see Linker
}

// Linked implements Linker.
func (f Func) Linked(read func(path string) ([]byte, error), params map[string]any) ([]string, error) {
	if f.L == nil {
		return nil, nil
	}
	return f.L(read, params)
}

// Spec implements Operation.
func (f Func) Spec() Spec { return f.S }

// Run implements Operation.
func (f Func) Run(ctx context.Context, env *Env) (*Result, error) { return f.F(ctx, env) }

var (
	mu  sync.RWMutex
	ops = map[string]Operation{}
)

// Register adds an operation; a duplicate id is a programming error.
func Register(o Operation) {
	s := o.Spec()
	mu.Lock()
	defer mu.Unlock()
	if _, dup := ops[s.ID]; dup {
		panic("duplicate operation " + s.ID)
	}
	if s.ID == "" || s.Domain == "" || s.Title == "" || s.Params == nil {
		panic(fmt.Sprintf("operation %q needs an id, domain, title and params", s.ID))
	}
	ops[s.ID] = o
}

// Get returns the operation with id.
func Get(id string) (Operation, bool) {
	mu.RLock()
	defer mu.RUnlock()
	o, ok := ops[id]
	return o, ok
}

// All lists operations sorted by id.
func All() []Operation {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]Operation, 0, len(ops))
	for _, o := range ops {
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Spec().ID < out[j].Spec().ID })
	return out
}
