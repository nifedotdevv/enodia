package daemon

import (
	"time"
)

// ProtocolVersion is the socket protocol's version.
//
// The protocol is JSON lines: the client writes one Request per line and
// reads one Response per line, and may send several requests on one
// connection. It is built to grow without breaking clients:
//   - both sides ignore fields they do not know;
//   - a new request type, such as Phase 2's check_edit or claim, carries
//     its arguments in a field named after it (`"check_edit": {...}`), and
//     its answer comes back the same way in the Response;
//   - a daemon answers a type it does not know with CodeUnknownType, so a
//     newer client can tell an older daemon apart and fall back;
//   - V goes up only for a change old clients cannot ignore. A daemon
//     refuses requests with a V newer than its own (CodeUnsupportedVersion).
const ProtocolVersion = 1

// Request types.
const (
	TypePing     = "ping"     // is the daemon up, and which one
	TypeStatus   = "status"   // agents, overlaps, conflicts and daemon health
	TypeShutdown = "shutdown" // stop; the connection closes once the daemon has stopped
	// TypeCheckEdit asks, for a hook, which agent is calling and what is
	// known about the file it is about to read or edit.
	TypeCheckEdit = "check_edit"
	// TypeAgentEvent tells the daemon, for a hook, what an agent did: a
	// confirmed edit, a subagent's launch or stop, the session's end. It
	// answers only ok.
	TypeAgentEvent = "agent_event"
	// TypeWhoOwns, TypePeers and TypeReportDone answer the MCP server's
	// tools (enodia mcp), from memory. Each request carries the MCP call's
	// tool use ID, which the PreToolUse hook on mcp__enodia__* recorded
	// with its session, agent and folder: that tells which agent calls.
	TypeWhoOwns    = "who_owns"
	TypePeers      = "peers"
	TypeReportDone = "report_done"
	// TypeClaim claims files for the agent whose worktree holds the
	// caller's folder, or releases them.
	TypeClaim = "claim"
)

// Request is one line from a client.
type Request struct {
	V    int    `json:"v"`            // protocol version the client speaks
	ID   string `json:"id,omitempty"` // echoed in the response
	Type string `json:"type"`

	CheckEdit  *CheckEditRequest  `json:"check_edit,omitempty"`
	Claim      *ClaimRequest      `json:"claim,omitempty"`
	AgentEvent *AgentEventRequest `json:"agent_event,omitempty"`
	WhoOwns    *WhoOwnsRequest    `json:"who_owns,omitempty"`
	Peers      *PeersRequest      `json:"peers,omitempty"`
	ReportDone *ReportDoneRequest `json:"report_done,omitempty"`
}

// Response is one line from the daemon.
type Response struct {
	V          int         `json:"v"`
	ID         string      `json:"id,omitempty"`
	Type       string      `json:"type"`
	OK         bool        `json:"ok"`
	Error      *Error      `json:"error,omitempty"`
	Ping       *Ping       `json:"ping,omitempty"`
	Status     *Status     `json:"status,omitempty"`
	CheckEdit  *CheckEdit  `json:"check_edit,omitempty"`
	Claim      *Claim      `json:"claim,omitempty"`
	AgentEvent *AgentEvent `json:"agent_event,omitempty"`
	WhoOwns    *WhoOwns    `json:"who_owns,omitempty"`
	Peers      *Peers      `json:"peers,omitempty"`
	ReportDone *ReportDone `json:"report_done,omitempty"`
}

// WhoOwnsRequest asks about one file. Path is absolute, or relative to
// the caller's folder.
type WhoOwnsRequest struct {
	Cwd       string `json:"cwd"`                   // the MCP server's folder, used when the tool use ID is unknown
	ToolUseID string `json:"tool_use_id,omitempty"` // the MCP call's _meta["claudecode/toolUseId"]
	Path      string `json:"path"`
}

// WhoOwns is a file's claim, the agents changing it and its conflicts.
type WhoOwns struct {
	Caller    *AgentRef        `json:"caller,omitempty"` // the agent asking, if known
	File      string           `json:"file,omitempty"`   // relative to its worktree; absent outside the repository
	Claim     *ClaimStatus     `json:"claim,omitempty"`
	ClaimedBy *AgentRef        `json:"claimed_by,omitempty"` // the subagent that made the explicit claim, if it shares a folder
	Changes   []AgentChange    `json:"changes"`
	Conflicts []ConflictStatus `json:"conflicts"`
}

// PeersRequest asks who else is working.
type PeersRequest struct {
	Cwd       string `json:"cwd"`
	ToolUseID string `json:"tool_use_id,omitempty"`
}

// Peers lists every agent but the caller.
type Peers struct {
	Caller *AgentRef `json:"caller,omitempty"`
	Peers  []Peer    `json:"peers"`
	More   int       `json:"more,omitempty"` // agents left out
}

// Peer is one other agent's work, as facts: no launch description or
// other free text.
type Peer struct {
	Agent      AgentRef   `json:"agent"`
	Branch     string     `json:"branch,omitempty"`
	Worktree   string     `json:"worktree,omitempty"` // relative to the caller's folder; absent for the caller's own
	Changed    []string   `json:"changed"`            // files it changed or deleted
	Created    []string   `json:"created"`            // files it added
	MoreFiles  int        `json:"more_files,omitempty"`
	Claims     []string   `json:"claims"` // files it holds a claim on
	LastChange *time.Time `json:"last_change,omitempty"`
	Stopped    bool       `json:"stopped,omitempty"`
	Done       *time.Time `json:"done,omitempty"` // when it called report_done
}

// ReportDoneRequest says the caller has finished.
type ReportDoneRequest struct {
	Cwd       string `json:"cwd"`
	ToolUseID string `json:"tool_use_id,omitempty"`
}

// ReportDone is what report_done did: the explicit claims it released.
type ReportDone struct {
	Agent    AgentRef  `json:"agent"`
	Released []string  `json:"released"`
	Done     time.Time `json:"done"`
}

// Error codes.
const (
	CodeBadRequest         = "bad_request"         // not valid JSON, missing v, or too long
	CodeUnsupportedVersion = "unsupported_version" // v is newer than the daemon's
	CodeUnknownType        = "unknown_type"        // a request type this daemon does not know
	CodeNotAgent           = "not_agent"           // a claim from a folder in no agent's worktree
)

// Error is a failed request.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Ping says which daemon answered.
type Ping struct {
	PID      int       `json:"pid"`
	Version  string    `json:"version"` // Enodia's version
	Protocol int       `json:"protocol"`
	Repo     string    `json:"repo"`
	Started  time.Time `json:"started"`
	Ready    bool      `json:"ready"` // first snapshots and their merge checks are done
}

// CheckEditRequest is one hook call: who is calling, from where, and the
// file. The hook sends paths absolute, with symlinks resolved as far as
// they exist. SessionID and AgentID name the listener, the context a
// warning lands in, so no fact is told to it twice.
type CheckEditRequest struct {
	Harness   string `json:"harness"`               // "claude-code"
	Event     string `json:"event,omitempty"`       // the harness's event: EventPreToolUse, EventSessionStart, EventSubagentStart, ...
	Source    string `json:"source,omitempty"`      // SessionStart's source: startup, resume, clear or compact
	Tool      string `json:"tool,omitempty"`        // e.g. Read, Edit, Write
	ToolUseID string `json:"tool_use_id,omitempty"` // the harness's ID for this tool call
	SessionID string `json:"session_id,omitempty"`
	AgentID   string `json:"agent_id,omitempty"` // the harness's subagent ID; empty in the main thread
	AgentType string `json:"agent_type,omitempty"`
	Cwd       string `json:"cwd"`
	Path      string `json:"path,omitempty"` // empty for a tool with no file
	// Reads: for a PreToolUse on Bash, the files its command reads, as
	// far as the hook can tell (absolute); never the command itself. Each
	// is answered as a Read, and Bash is never blocked.
	Reads []string `json:"reads,omitempty"`
}

// Hook events the daemon decides on, as Claude Code names them.
const (
	EventPreToolUse    = "PreToolUse"    // Read, Edit, Write, NotebookEdit: warn, or block an edit; Bash: warn about the files it reads
	EventSessionStart  = "SessionStart"  // a roster of other agents' files; clear and compact also reset what the session was told
	EventSubagentStart = "SubagentStart" // a roster for the new subagent
)

// Hook events sent as agent_event: they decide nothing.
const (
	EventPostToolUse  = "PostToolUse"  // an edit ran (Edit, Write, NotebookEdit), or a subagent was launched (Agent)
	EventSubagentStop = "SubagentStop" // a subagent finished; its marks stay
	EventSessionEnd   = "SessionEnd"   // the session ended: its agents and marks go
)

// AgentEventRequest is what an agent did, from a hook.
type AgentEventRequest struct {
	Harness   string `json:"harness"`
	Event     string `json:"event"` // EventPostToolUse, EventSubagentStop or EventSessionEnd
	Tool      string `json:"tool,omitempty"`
	ToolUseID string `json:"tool_use_id,omitempty"`
	SessionID string `json:"session_id"`
	AgentID   string `json:"agent_id,omitempty"` // empty in the main thread
	AgentType string `json:"agent_type,omitempty"`
	Cwd       string `json:"cwd"`
	Path      string `json:"path,omitempty"` // the file an edit tool changed
	// PostToolUse on Agent: the subagent it launched, its type, and the
	// launch description. The description is free text: it is shown in
	// enodia status and never in another agent's context.
	Subagent     string `json:"subagent,omitempty"`
	SubagentType string `json:"subagent_type,omitempty"`
	Description  string `json:"description,omitempty"`
}

// AgentEvent is the answer to an agent_event: whether the daemon took
// anything from it.
type AgentEvent struct {
	Noted bool `json:"noted"`
}

// SessionStart sources that start the session's context over, so it has
// lost every warning: the daemon forgets what it told the session.
const (
	SourceClear   = "clear"
	SourceCompact = "compact"
)

// Decisions in a check_edit answer.
const (
	DecisionWarn  = "warn"  // add the facts (or the roster) to the agent's context
	DecisionBlock = "block" // deny the tool call, with the facts as the reason
)

// CheckEdit is the daemon's answer to a check_edit request: facts from
// memory, never text to show as is.
type CheckEdit struct {
	// Ready is false while the first snapshots and merge checks are
	// running: facts may be missing.
	Ready bool `json:"ready"`
	// Agent is the agent whose worktree holds the caller's cwd; absent
	// when no agent's does (for example the main checkout on the base).
	Agent *AgentRef `json:"agent,omitempty"`
	// File is the path relative to the worktree holding it,
	// slash-separated; absent when the path is outside every worktree
	// the daemon knows.
	File      string           `json:"file,omitempty"`
	Changes   []AgentChange    `json:"changes"`         // every agent changing File, the caller's agent included, sorted by name
	Conflicts []ConflictStatus `json:"conflicts"`       // every conflict in File, sorted by agents
	Claim     *ClaimStatus     `json:"claim,omitempty"` // the claim on File, the caller's own included; absent if none

	// What the hook does, decided from the facts that survived the
	// re-check and what this listener has been told before: "" (print
	// nothing), DecisionWarn or DecisionBlock. The hook builds its text
	// from Facts or Roster alone.
	Decision string `json:"decision,omitempty"`
	// Enforce is the daemon's enodia.enforce: off, once or strict.
	Enforce string `json:"enforce,omitempty"`
	// Facts are what a warning or block says, about File: every fact the
	// listener hasn't been told, conflicts first; a block also repeats
	// the confirmed conflicts it was told about (Told set): in once those
	// a Read warned about, in strict every one.
	Facts []Fact `json:"facts,omitempty"`
	// Roster answers SessionStart and SubagentStart: per other agent, the
	// files it is changing, has created or has claimed, newest first.
	Roster []RosterEntry `json:"roster,omitempty"`
}

// Kinds of fact.
const (
	FactConflict = "conflict" // merging the caller's agent's work with another's would conflict in the file (confirmed by the re-check)
	FactChanging = "changing" // another agent is changing (or has deleted, or renamed) the file
	FactCreated  = "created"  // another agent has created the file
	FactClaimed  = "claimed"  // another agent holds the file's claim
	// FactUnread: a Write would replace the file, which another agent
	// sharing the caller's folder changed (or created) since the caller
	// last read it, or which the caller never read. Only with a Write; it
	// blocks it once (every time in strict, never in off).
	FactUnread = "unread"
	// FactAddAdd: a Write would create the file in the caller's
	// worktree, which another agent's worktree has created (Change "A")
	// or claimed (Claim): merging the two would be an add/add conflict.
	// Only with a Write of a new file; it blocks it once (in strict, a
	// created file every time until the caller has read the other's copy;
	// never in off).
	FactAddAdd = "add_add"
)

// Fact is one thing another agent, or the base branch, is doing to a
// file: structured, so the hook's text never carries free text from
// another agent.
type Fact struct {
	Kind  string   `json:"kind"`  // one of the Fact* kinds
	File  string   `json:"file"`  // relative to the worktree, slash-separated
	Agent AgentRef `json:"agent"` // the other agent, or the base branch
	// Worktree is the other agent's worktree, relative to the caller's
	// (or to the main checkout); absent for the base branch.
	Worktree string `json:"worktree,omitempty"`
	Change   string `json:"change,omitempty"`   // changing and created: A, M, D or R
	Claim    string `json:"claim,omitempty"`    // claimed: ClaimFirstChange or ClaimExplicit
	Conflict string `json:"conflict,omitempty"` // conflict: its type, such as content or modify/delete
	// At is when: the file's last change for changing and created (when
	// Enodia saw a deletion), the claim's start for claimed; absent for a
	// conflict, which was re-checked just now.
	At   *time.Time `json:"at,omitempty"`
	Told bool       `json:"told,omitempty"` // told before, at a Read or a block; only in a block
	// NeverRead: for unread, the caller has not read the file at all; for
	// add_add, it has not read the other agent's copy.
	NeverRead bool `json:"never_read,omitempty"`
	// ReadCurrent: for add_add, the caller has read the other agent's
	// copy since its last change (in once, the Write is still blocked once).
	ReadCurrent bool `json:"read_current,omitempty"`
	// For an agent known from hooks (a session's main thread or a
	// subagent): whether it belongs to the listener's session, and works
	// in the listener's folder.
	ThisSession bool `json:"this_session,omitempty"`
	InFolder    bool `json:"in_folder,omitempty"`
}

// RosterEntry is one other agent's files, for a session or subagent that
// is starting.
type RosterEntry struct {
	Agent       AgentRef `json:"agent"`
	Worktree    string   `json:"worktree,omitempty"`     // relative to the caller's worktree (or the main checkout)
	Files       []Fact   `json:"files"`                  // newest first, at most rosterFiles
	More        int      `json:"more,omitempty"`         // files left out
	ThisSession bool     `json:"this_session,omitempty"` // as in Fact
	InFolder    bool     `json:"in_folder,omitempty"`
}

// ClaimRequest claims files for the agent whose worktree holds Cwd (the
// deepest one), or releases its explicit claims. Paths are absolute, with
// symlinks resolved as far as they exist, and must be inside that
// worktree. A file need not exist yet.
type ClaimRequest struct {
	Cwd       string   `json:"cwd"`
	Paths     []string `json:"paths"`
	Release   bool     `json:"release,omitempty"`
	ToolUseID string   `json:"tool_use_id,omitempty"` // from the MCP server: the call the hook recorded
}

// Claim is the answer to a claim request: one result per path, in the
// request's order.
type Claim struct {
	Agent   AgentRef      `json:"agent"`
	By      *AgentRef     `json:"by,omitempty"` // the subagent that asked, when it shares Agent's folder
	Results []ClaimResult `json:"results"`
}

// Results of a claim request, for one path.
const (
	ClaimClaimed     = "claimed"      // the agent holds an explicit claim now
	ClaimAlready     = "already"      // the agent already held one
	ClaimTaken       = "taken"        // another agent holds the file (see Claim), or a sibling subagent sharing the folder made the claim (see ClaimedBy)
	ClaimReleased    = "released"     // the agent's explicit claim is gone; Claim says who holds the file now, if anyone
	ClaimNotClaimed  = "not_claimed"  // the agent held no claim on the file
	ClaimWhileChange = "while_change" // a first-change claim lasts while the agent changes the file; it cannot be released
	ClaimOutside     = "outside"      // the path is not a file in the agent's worktree
)

// ClaimResult is what a claim request did to one path.
type ClaimResult struct {
	Path   string       `json:"path"`            // as requested
	File   string       `json:"file,omitempty"`  // relative to the worktree, slash-separated; absent for ClaimOutside
	Result string       `json:"result"`          // one of the Claim* results
	Claim  *ClaimStatus `json:"claim,omitempty"` // the claim on File afterwards, if any
	// ClaimedBy: the subagent sharing the folder that made the claim, when
	// it is not the caller (Result is then ClaimTaken).
	ClaimedBy *AgentRef `json:"claimed_by,omitempty"`
}

// Kinds of claim.
const (
	ClaimFirstChange = "first_change" // the agent changed the file first, or it passed to the agent when the one before let go
	ClaimExplicit    = "explicit"     // the agent asked for it, with enodia claim
)

// ClaimStatus says an agent owns a file. Claims only inform: none blocks
// an edit.
type ClaimStatus struct {
	File   string    `json:"file"` // relative to the worktree, slash-separated
	Agent  AgentRef  `json:"agent"`
	Branch string    `json:"branch,omitempty"` // the agent's branch when it claimed the file
	Kind   string    `json:"kind"`             // ClaimFirstChange or ClaimExplicit
	Since  time.Time `json:"since"`
}

// AgentChange is one agent's change to a file.
type AgentChange struct {
	Agent   AgentRef `json:"agent"`
	Kind    string   `json:"kind"`               // A, M, D or R
	Path    string   `json:"path"`               // the file's path in the agent's work
	OldPath string   `json:"old_path,omitempty"` // renames only
}

// Status is the full picture, built from memory.
type Status struct {
	Repo      string           `json:"repo"`
	Base      string           `json:"base"`
	Ready     bool             `json:"ready"`     // first snapshots and their merge checks are done
	Agents    []AgentStatus    `json:"agents"`    // sorted by name
	Overlaps  []OverlapStatus  `json:"overlaps"`  // sorted by file
	Conflicts []ConflictStatus `json:"conflicts"` // sorted by agents, then file
	Claims    []ClaimStatus    `json:"claims"`    // sorted by file
	Daemon    DaemonStatus     `json:"daemon"`
}

// AgentRef names an agent.
type AgentRef struct {
	ID   string `json:"id"` // worktree path; for the base branch, "base:" and its name; for an agent known from hooks, "session:<session>/<agent>"
	Name string `json:"name"`
	Base bool   `json:"base,omitempty"` // the base branch, not an agent
	// A Claude Code session's main thread or subagent (also a worktree
	// subagent's worktree): its session, its agent_id ("" for the main
	// thread) and its agent_type.
	Session  string `json:"session,omitempty"`
	Subagent string `json:"subagent,omitempty"`
	Type     string `json:"type,omitempty"`
}

// AgentStatus is one agent's current work.
type AgentStatus struct {
	ID           string       `json:"id"` // worktree path
	Name         string       `json:"name"`
	Branch       string       `json:"branch,omitempty"` // short branch name; empty when detached
	Detached     bool         `json:"detached,omitempty"`
	Head         string       `json:"head,omitempty"`
	ChangedFiles int          `json:"changed_files"`
	Changes      []FileChange `json:"changes"`
	// LastChange is when the agent last changed one of its changed files
	// (the newest modification time), or when Enodia saw the change if
	// those files are gone; absent when there are no changes.
	LastChange *time.Time `json:"last_change,omitempty"`
	Error      string     `json:"error,omitempty"` // the last snapshot failure, until the next success
	Counters   Counters   `json:"counters"`        // what hooks called from this agent's worktree (or by this subagent) were told

	// A Claude Code session's main thread or subagent, known from hooks
	// (its changes are the edits it made), or a worktree subagent's
	// worktree (its changes come from snapshots).
	Session     string `json:"session,omitempty"`
	Subagent    string `json:"subagent,omitempty"`    // agent_id; empty for the main thread
	Type        string `json:"type,omitempty"`        // agent_type
	Description string `json:"description,omitempty"` // launch description: free text, capped, status only
	Folder      string `json:"folder,omitempty"`      // the worktree it works in; for agents known from hooks
	Stopped     bool   `json:"stopped,omitempty"`     // SubagentStop seen; its changes stay until the session ends or they are committed
	// For a worktree agent that sessions work in: how many of its changed
	// files no hook-known agent edited (Bash, another tool, or by hand),
	// reported as made by "a subagent of session X".
	Sessions     []string   `json:"sessions,omitempty"`
	Unattributed int        `json:"unattributed,omitempty"`
	Done         *time.Time `json:"done,omitempty"` // report_done, until its next claim or edit
}

// Counters count what hooks told agents, since the daemon started.
type Counters struct {
	Warnings          int64 `json:"warnings"`            // warnings sent: at a Read, with an edit, and rosters
	Blocks            int64 `json:"blocks"`              // edits denied
	Retries           int64 `json:"retries"`             // first edit attempt on a file after a block on it
	EditsAfterWarning int64 `json:"edits_after_warning"` // first edit of a file that went ahead after a warning about it
}

// FileChange is one changed file relative to the base.
type FileChange struct {
	Kind    string `json:"kind"` // A, M, D or R
	Path    string `json:"path"`
	OldPath string `json:"old_path,omitempty"` // renames only
}

// OverlapStatus is a file two or more agents are changing.
type OverlapStatus struct {
	File   string     `json:"file"`
	Agents []AgentRef `json:"agents"`
}

// ConflictStatus says merging two agents' work would conflict in one file.
type ConflictStatus struct {
	Type string   `json:"type"` // content, add/add, modify/delete, rename/delete, ...
	File string   `json:"file"`
	A    AgentRef `json:"a"`
	B    AgentRef `json:"b"`
}

// DaemonStatus is the daemon's health.
type DaemonStatus struct {
	PID           int        `json:"pid"`
	Version       string     `json:"version"`
	Protocol      int        `json:"protocol"`
	Started       time.Time  `json:"started"`
	UptimeSeconds int64      `json:"uptime_seconds"`
	LastCheck     *time.Time `json:"last_check,omitempty"` // when the last merge check finished
	LastError     string     `json:"last_error,omitempty"` // the last engine-wide error
	Hooks         *HookStats `json:"hooks,omitempty"`      // absent until the first hook call
	ClaimsLog     ClaimsLog  `json:"claims_log"`
	Enforce       string     `json:"enforce"`  // enodia.enforce, read at start: off, once or strict
	Counters      Counters   `json:"counters"` // every agent's, those of agents now gone and of callers in no agent's worktree included
}

// ClaimsLog is the state of the claims log in git. The daemon writes it
// at most once a second while claims change, and once when it stops.
type ClaimsLog struct {
	Ref     string     `json:"ref"`               // refs/enodia/claims
	Commit  string     `json:"commit,omitempty"`  // where the ref was when last read or written; absent while it does not exist
	Written *time.Time `json:"written,omitempty"` // when this daemon last wrote it
	Pending int        `json:"pending"`           // claim events not written yet
	Error   string     `json:"error,omitempty"`   // the last failure to read or write it, until the next success
}

// HookStats counts check_edit requests and times the daemon's answers:
// from reading a request to having its answer ready to send, over the
// most recent requests (at most hookWindow of them). A call is counted
// before its answer is sent.
type HookStats struct {
	Calls int64   `json:"calls"` // since the daemon started
	P50Ms float64 `json:"p50_ms"`
	P99Ms float64 `json:"p99_ms"`
	MaxMs float64 `json:"max_ms"`
}
