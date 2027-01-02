package actions

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/apv022/crimson/internal/events"
	"github.com/apv022/crimson/internal/packs"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/workspace"
)

// packJobs are the installations that go on when the call that started them
// has returned.
type packJobs struct {
	mu     sync.Mutex
	cancel []context.CancelFunc
	wg     sync.WaitGroup
	closed bool
}

func (j *packJobs) start(f func(context.Context)) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	j.cancel = append(j.cancel, cancel)
	j.wg.Go(func() { f(ctx) })
	return true
}

func (j *packJobs) stop() {
	j.mu.Lock()
	j.closed = true
	for _, c := range j.cancel {
		c()
	}
	j.mu.Unlock()
	j.wg.Wait()
}

// packsChanged makes new programs known without a restart.
func (c *Core) packsChanged() {
	c.Tools.Reset()
	if p, _, _, ok := c.Tools.Packs.Tool("bwrap"); ok {
		c.Sandbox.Offer(p)
	}
}

// installPacks unpacks in the background and closes the channel when done.
func (c *Core) installPacks(names []string, o packs.Options) <-chan packResult {
	done := make(chan packResult, 1)
	var last time.Time
	var phase string
	o.Report = func(s packs.Step) {
		if s.Phase != phase || time.Since(last) > 500*time.Millisecond {
			phase, last = s.Phase, time.Now()
			c.Hub.Publish(events.Event{Type: "packs", Data: s})
		}
	}
	if !c.packs.start(func(ctx context.Context) {
		r, err := c.Tools.Packs.Install(ctx, names, o)
		c.packsChanged()
		c.Hub.Publish(events.Event{Type: "packs", Data: map[string]bool{"finished": true}})
		done <- packResult{r, err}
	}) {
		done <- packResult{err: Errorf("unavailable", "Crimson is stopping")}
	}
	return done
}

type packResult struct {
	*packs.Result
	err error
}

// UnpackPending unpacks the packs that came beside the program, as on the
// first start of the Sol app. It returns at once.
func (c *Core) UnpackPending() {
	names := c.Tools.Packs.Pending()
	if len(names) == 0 {
		return
	}
	log.Printf("unpacking solver packs in the background: %s", strings.Join(names, ", "))
	go func() {
		for _, n := range names { // one that cannot be used here must not hold up the others
			if r := <-c.installPacks([]string{n}, packs.Options{}); r.err != nil {
				log.Printf("solver packs: %v", r.err)
			} else {
				log.Printf("the %s pack is ready", n)
			}
		}
	}()
}

func init() {
	pack := func() *schema.Schema { return schema.Str("Pack").Doc("A name from the packs action, such as core") }
	register(&Action{Name: "packs", Summary: "The solver packs of this Crimson: what each holds, whether it is unpacked, and the progress of an installation.", Quiet: true,
		Returns: "{packs: [{name, state: installed, available, outdated, installing or missing, tools, packed_bytes, installed_bytes, progress, problem}], folder}; with name also its components with licences and sources",
		Params:  schema.Obj(schema.F("name", pack())),
		Run: func(c *Call) (any, error) {
			s := c.Core.Tools.Packs
			out := map[string]any{"folder": s.Dir}
			name := str(c.Args, "name")
			list := s.Statuses()
			if name != "" {
				if !slices.Contains(s.Names(), name) {
					return nil, Errorf("not_found", "there is no pack %q; this Crimson has %s", name, strings.Join(s.Names(), ", "))
				}
				list = slices.DeleteFunc(list, func(p packs.Status) bool { return p.Name != name })
				if m, err := s.Manifest(name); err == nil {
					out["components"] = m.Components
				}
			}
			out["packs"] = list
			return out, nil
		}})

	register(&Action{Name: "pack_install", Effect: Write, Level: workspace.LevelRun, Summary: "Unpack solver packs from the files that came with Crimson. Only the packs this Crimson was built with are accepted, and nothing is downloaded.",
		Returns: "{installed, unchanged}, or {status: installing} when wait ends first: then follow it with packs",
		Params: schema.Obj(
			schema.F("names", schema.ArrayOf("Packs", pack()).Doc("Without it, every pack whose file is here")),
			schema.F("from", schema.Str("Folder").Doc("Where the .pack files are. Without it, the packs folder beside the program").Adv()),
			schema.F("repair", schema.Bool("Unpack again").Doc("Write the files of an installed pack again").Adv()),
			schema.F("wait", schema.Int("Seconds to wait").Range(0, 3600).With(600).Adv())),
		Run: func(c *Call) (any, error) {
			s := c.Core.Tools.Packs
			o := packs.Options{From: str(c.Args, "from")}
			o.Repair, _ = c.Args["repair"].(bool)
			var names []string
			list, _ := c.Args["names"].([]any)
			for _, n := range list {
				names = append(names, fmt.Sprint(n))
			}
			if len(names) == 0 {
				if names = s.Here(o.From); len(names) == 0 {
					return nil, Errorf("not_found", "no pack files are here; name the folder that holds them (from)")
				}
			}
			wait, _ := c.Args["wait"].(float64)
			done := c.Core.installPacks(names, o)
			select {
			case r := <-done:
				if r.err != nil {
					return nil, Errorf("unavailable", "%v", r.err)
				}
				return r.Result, nil
			case <-time.After(time.Duration(wait) * time.Second):
			case <-c.Ctx.Done():
			}
			return map[string]any{"status": "installing", "names": names}, nil
		}})

	register(&Action{Name: "pack_verify", Summary: "Compare every file of an unpacked pack with its hash and start its programs. Takes some seconds.",
		Returns: "{ok, files, changed, missing, problem}",
		Params:  schema.Obj(schema.R("name", pack())),
		Run: func(c *Call) (any, error) {
			r, err := c.Core.Tools.Packs.Verify(c.Ctx, str(c.Args, "name"))
			if err != nil {
				return nil, Errorf("not_found", "%v", err)
			}
			return r, nil
		}})

	register(&Action{Name: "pack_remove", Effect: Destructive, Summary: "Delete an unpacked solver pack. Studies that need its programs stop working until it is installed again; projects are not touched.",
		Returns: "{removed}",
		Params: schema.Obj(schema.R("name", pack()),
			schema.F("version", schema.Str("Folder name").Doc("One of old_versions, to delete only that and keep the version in use"))),
		Run: func(c *Call) (any, error) {
			gone, err := c.Core.Tools.Packs.Remove(str(c.Args, "name"), str(c.Args, "version"))
			c.Core.packsChanged()
			c.Core.Hub.Publish(events.Event{Type: "packs", Data: map[string]bool{"finished": true}})
			if err != nil {
				return nil, Errorf("conflict", "%v", err)
			}
			return map[string]any{"removed": gone}, nil
		}})
}
