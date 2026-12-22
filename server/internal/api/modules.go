package api

// Extension points for optional modules. The core never refers to a
// module by name: a module registers itself from an init function in a file that is only
// compiled with its build tag (commercial modules: `-tags commercial`, files named
// commercial_*.go), and the core calls the hooks below. Without any module the hooks do
// nothing, the module's routes do not exist (404) and clients see no trace of it.

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Module is one optional feature compiled into the binary.
type Module struct {
	// Name is a stable lowercase identifier; it is listed in GET /me
	// (workspace.modules) so clients can tell which features exist.
	Name string
	// Routes adds routes under /api/v1. Use s.authed, s.owner and the other wrappers.
	Routes func(s *Server, r chi.Router)
	// Load applies the module's stored settings; called once at startup after New.
	Load func(s *Server, ctx context.Context)
	// Workspace adds keys to the workspace object of GET /me.
	Workspace func(s *Server, out map[string]any)
	// MessageContentGone runs in the transaction that edits, deletes or purges a message,
	// so copies the module derived from its text go with it.
	MessageContentGone func(ctx context.Context, tx pgx.Tx, messageID uuid.UUID) error
	// NotifyCandidates gets the members of a conversation a new message went to (sender
	// excluded) and returns those the module may notify even when they are offline, for
	// example people with a registered phone. The core judges them by the same rules as
	// online people and passes the ones that qualify to Notified.
	NotifyCandidates func(s *Server, ctx context.Context, members []uuid.UUID) []uuid.UUID
	// Notified gets everyone a new message notifies: online people and the module's
	// candidates. It runs after the WebSocket `notify` events are sent and must not block.
	Notified func(s *Server, ctx context.Context, n NotifiedMessage)
	// Run starts the module's background work; it is called from Server.Run in its own
	// goroutine and must return when ctx is done.
	Run func(s *Server, ctx context.Context)
	// UserPush delivers a notification that is not about a message (e.g. an incoming call)
	// to people's phones. Other modules send one with Server.PushToUsers; a module that can
	// reach phones implements it. It must not block.
	UserPush func(s *Server, ctx context.Context, n UserNotice)
	// Commands adds subcommands to the app binary: `app <Name> <args...>`. The core's own
	// commands (serve, migrate, admin, ...) take precedence over a module's of the same name.
	Commands []Command
	// MCPTools adds tools to the MCP service (/mcp). They run as the employee
	// whose AI app calls them; a name used by a core tool or another module fails startup.
	MCPTools []*MCPTool
}

// Command is one subcommand a module adds to the app binary. Run gets a server set up
// like `serve` does (configuration, database migrated, the owner's services and every
// module's Load), but no HTTP listener and no background workers.
type Command struct {
	// Name is the first argument, lowercase letters, digits and dashes, e.g. "desktop-release".
	Name string
	// Usage is shown in `app` help: one or more lines, each starting with the command name.
	Usage string
	// Run gets the arguments after Name. It prints results to out; an error ends the
	// command with exit code 1.
	Run func(ctx context.Context, s *Server, args []string, out io.Writer) error
}

// Notice is one person a message notifies and why: mention, keyword, dm, group_dm or all.
type Notice struct {
	UserID uuid.UUID
	Reason string
}

// NotifiedMessage is a new message and the people it notifies.
type NotifiedMessage struct {
	Conv       *convRow
	Msg        *msgRow
	Root       *msgRow // thread root when the message is a thread reply
	Recipients []Notice
}

// UserNotice is a notification for people's phones that is not about a message.
// Texts are localization keys with arguments (the app's string files hold the words) or
// plain text; a key wins when both are set.
type UserNotice struct {
	Users     []uuid.UUID
	TitleKey  string
	TitleArgs []string
	Title     string
	BodyKey   string
	BodyArgs  []string
	Body      string
	// Data is handed to the app when the notification is opened.
	Data map[string]string
	// Call marks an incoming call: a ringing sound and the calls channel where the platform
	// has one, delivered at once or not at all.
	Call bool
	// TTL drops the notification when it cannot be delivered in time (0: the default).
	TTL time.Duration
	// Collapse replaces an earlier notification with the same key.
	Collapse string
}

// PushToUsers hands n to the modules that reach phones; without one it does nothing.
func (s *Server) PushToUsers(ctx context.Context, n UserNotice) {
	if len(n.Users) == 0 {
		return
	}
	for _, m := range Modules() {
		if m.UserPush != nil {
			m.UserPush(s, ctx, n)
		}
	}
}

var (
	modulesMu sync.Mutex
	modules   []Module
)

// RegisterModule adds a module. Call it from init.
func RegisterModule(m Module) {
	modulesMu.Lock()
	defer modulesMu.Unlock()
	for _, x := range modules {
		if x.Name == m.Name {
			panic("api: module registered twice: " + m.Name)
		}
	}
	if err := checkCommands(append(append([]Module(nil), modules...), m)); err != nil {
		panic("api: " + err.Error())
	}
	if err := checkMCPTools(append(append([]Module(nil), modules...), m)); err != nil {
		panic("api: " + err.Error())
	}
	modules = append(modules, m)
	sort.Slice(modules, func(i, j int) bool { return modules[i].Name < modules[j].Name })
}

// Modules lists the registered modules in name order.
func Modules() []Module {
	modulesMu.Lock()
	defer modulesMu.Unlock()
	return append([]Module(nil), modules...)
}

// ModuleNames lists the names of the registered modules, for clients and the version output.
func ModuleNames() []string {
	out := []string{}
	for _, m := range Modules() {
		out = append(out, m.Name)
	}
	return out
}

// FindCommand returns the module command called name, if a module registered one.
func FindCommand(name string) (Command, bool) {
	return findCommand(Modules(), name)
}

// CommandUsage is the help text of every module command, one block per command, for `app` help.
// It is empty without modules.
func CommandUsage() string {
	return commandUsage(Modules())
}

func findCommand(mods []Module, name string) (Command, bool) {
	for _, m := range mods {
		for _, c := range m.Commands {
			if c.Name == name {
				return c, true
			}
		}
	}
	return Command{}, false
}

func commandUsage(mods []Module) string {
	var b strings.Builder
	for _, m := range mods {
		for _, c := range m.Commands {
			for _, l := range strings.Split(strings.TrimRight(c.Usage, "\n"), "\n") {
				b.WriteString("  " + l + "\n")
			}
		}
	}
	return b.String()
}

// checkCommands rejects a command without a valid name, usage or Run, and a name used twice.
func checkCommands(mods []Module) error {
	seen := map[string]string{}
	for _, m := range mods {
		for _, c := range m.Commands {
			if !validCommandName(c.Name) || c.Run == nil || !strings.HasPrefix(c.Usage, c.Name) {
				return fmt.Errorf("module %s: command %q needs a lowercase name, a Run function and a usage starting with the name", m.Name, c.Name)
			}
			if other, dup := seen[c.Name]; dup {
				return fmt.Errorf("command %q registered by modules %s and %s", c.Name, other, m.Name)
			}
			seen[c.Name] = m.Name
		}
	}
	return nil
}

func validCommandName(n string) bool {
	if n == "" || n[0] == '-' || n[len(n)-1] == '-' {
		return false
	}
	for _, r := range n {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

// state returns the module's per-server state, creating it with mk on first use.
// Modules keep their live clients here, not in package variables, so tests can run
// several servers side by side.
//
//nolint:unused // extension API: unused in a build without modules (the community edition)
func (s *Server) state(name string, mk func() any) any {
	v, _ := s.modState.LoadOrStore(name, mk())
	return v
}

func (s *Server) moduleRoutes(r chi.Router) {
	for _, m := range Modules() {
		if m.Routes != nil {
			m.Routes(s, r)
		}
	}
}

func (s *Server) runModules(ctx context.Context) {
	for _, m := range Modules() {
		if m.Run != nil {
			go m.Run(s, ctx)
		}
	}
}

func (s *Server) loadModules(ctx context.Context) {
	for _, m := range Modules() {
		if m.Load != nil {
			m.Load(s, ctx)
		}
	}
}

func (s *Server) moduleWorkspace(out map[string]any) {
	out["modules"] = ModuleNames()
	for _, m := range Modules() {
		if m.Workspace != nil {
			m.Workspace(s, out)
		}
	}
}

// messageContentGone runs every module's MessageContentGone hook inside tx.
func messageContentGone(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	for _, m := range Modules() {
		if m.MessageContentGone != nil {
			if err := m.MessageContentGone(ctx, tx, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// moduleNotifyCandidates merges every module's NotifyCandidates; nil when no module has one.
func (s *Server) moduleNotifyCandidates(ctx context.Context, members []uuid.UUID) []uuid.UUID {
	var out []uuid.UUID
	for _, m := range Modules() {
		if m.NotifyCandidates != nil {
			out = append(out, m.NotifyCandidates(s, ctx, members)...)
		}
	}
	return out
}

func (s *Server) moduleNotified(ctx context.Context, n NotifiedMessage) {
	for _, m := range Modules() {
		if m.Notified != nil {
			m.Notified(s, ctx, n)
		}
	}
}

// checkMCPTools refuses a tool name used twice (core tools included) or a tool without a handler.
func checkMCPTools(mods []Module) error {
	seen := map[string]string{}
	for _, t := range coreMCPTools {
		seen[t.Name] = "core"
	}
	for _, m := range mods {
		for _, t := range m.MCPTools {
			if t == nil || t.Name == "" || t.Call == nil || t.Input == nil {
				return fmt.Errorf("module %s: MCP tool without name, input schema or handler", m.Name)
			}
			if by, ok := seen[t.Name]; ok {
				return fmt.Errorf("module %s: MCP tool %q is already defined by %s", m.Name, t.Name, by)
			}
			seen[t.Name] = m.Name
		}
	}
	return nil
}
