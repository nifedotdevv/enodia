package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"os"
	"sync"
	"time"

	"github.com/nifedotdevv/enodia/internal/claims"
	"github.com/nifedotdevv/enodia/internal/gitx"
	"github.com/nifedotdevv/enodia/internal/watcher"
)

// ErrAlreadyRunning is returned by Run when the repository already has a
// daemon.
var ErrAlreadyRunning = errors.New("already running")

const (
	maxRequestBytes = 64 << 10         // longest request line
	idleTimeout     = 30 * time.Second // a connection with no request for this long is closed
	writeTimeout    = 5 * time.Second
	readyTimeout    = 10 * time.Second // Options.Ready fires by then even if first snapshots or checks are still running

	// claimsDelay is how long the daemon gathers claim changes before
	// writing them to the log: at most one commit a second.
	claimsDelay = time.Second
	// claimsAttempts bounds how many times one write re-reads a claims ref
	// that something else keeps moving before it waits for the next try.
	claimsAttempts = 3
)

// Options configure a daemon.
type Options struct {
	Dir     string    // any folder inside the repository
	Git     *gitx.Git // nil: gitx.New()
	Paths   *Paths    // nil: DefaultPaths for the repository
	Version string    // Enodia's version, reported by ping and status

	// Results, if set, gets each engine result as one line.
	Results io.Writer
	// Log gets the daemon's own messages; discarded if nil.
	Log io.Writer
	// Ready, if set, is called once the socket is serving, every agent has
	// had its first snapshot and the merge checks those snapshots called
	// for have finished, or readyTimeout after serving starts, whichever
	// is first.
	Ready func(Ping)

	// For tests.
	wrapCheck    func(watcher.CheckFunc) watcher.CheckFunc
	allowUID     *int // the peer user ID to accept; os.Getuid() if nil
	readyTimeout time.Duration
	claimsDelay  time.Duration
}

// server is one running daemon.
type server struct {
	opts      Options
	log       *log.Logger
	store     *store
	claimsLog claims.Log
	ln        *net.UnixListener
	allowUID  int

	shutdown     chan struct{} // closed when a client asks the daemon to stop
	shutdownOnce sync.Once

	mu      sync.Mutex
	closing bool // set once shutdown starts; no new connections are served
	conns   map[net.Conn]bool
	waiters []net.Conn // clients that asked to stop; closed once the daemon has stopped
	wg      sync.WaitGroup
}

// Run runs the daemon for the repository containing opts.Dir until ctx
// is cancelled, a client sends shutdown, or the engine fails. It returns
// an error wrapping ErrAlreadyRunning if the repository already has a
// daemon. On return the socket is removed and the lock released.
func Run(ctx context.Context, opts Options) error {
	if opts.Git == nil {
		opts.Git = gitx.New()
	}
	logger := log.New(io.Discard, "", 0)
	if opts.Log != nil {
		logger = log.New(opts.Log, "enodia: ", log.LstdFlags|log.Lmsgprefix)
	}

	repo, err := FindRepo(ctx, opts.Git, opts.Dir)
	if err != nil {
		return err
	}
	cfg, err := watcher.LoadConfig(ctx, opts.Git, opts.Dir)
	if err != nil {
		return err
	}
	var paths Paths
	if opts.Paths != nil {
		paths = *opts.Paths
	} else if paths, err = DefaultPaths(repo); err != nil {
		return err
	}
	if err := EnsurePrivateDir(paths.RuntimeDir); err != nil {
		return err
	}

	// The lock decides who runs. A crashed daemon's lock is released by
	// the kernel, so holding it also proves any socket file is stale.
	lock, err := lockFile(paths.Lock)
	if errors.Is(err, errLocked) {
		return alreadyRunning(repo, paths)
	}
	if err != nil {
		return fmt.Errorf("locking %s: %w", paths.Lock, err)
	}
	defer lock.Close()

	if _, err := os.Lstat(paths.Socket); err == nil {
		if c, err := Dial(paths.Socket, 200*time.Millisecond); err == nil {
			c.Close()
			return alreadyRunning(repo, paths) // something answers there without the lock
		}
		if err := os.Remove(paths.Socket); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("removing stale socket: %w", err)
		}
		logger.Printf("removed a stale socket left by a daemon that did not stop cleanly: %s", paths.Socket)
	}

	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: paths.Socket, Net: "unix"})
	if err != nil {
		return fmt.Errorf("listening on %s: %w", paths.Socket, err)
	}
	ln.SetUnlinkOnClose(false) // removed below, before the lock is released
	defer os.Remove(paths.Socket)
	if err := os.Chmod(paths.Socket, 0o600); err != nil {
		ln.Close()
		return err
	}

	s := &server{
		opts:     opts,
		log:      logger,
		store:    newStore(repo.Root, cfg.BaseBranch(), opts.Version, os.Getpid(), time.Now()),
		ln:       ln,
		allowUID: os.Getuid(),
		shutdown: make(chan struct{}),
		conns:    map[net.Conn]bool{},
	}
	s.store.commonDir, s.store.enforce = repo.CommonDir, cfg.EnforceMode()
	if opts.allowUID != nil {
		s.allowUID = *opts.allowUID
	}
	logger.Printf("watching %s (base %s, enodia.enforce %s), pid %d, socket %s", repo.Root, cfg.BaseBranch(), cfg.EnforceMode(), os.Getpid(), paths.Socket)
	// Hooks find this daemon without git. If their walk would reach
	// another repository, they would fail silently: say so here.
	if hookRepo, err := FindRepoNoGit(opts.Dir); err != nil || hookRepo.CommonDir != repo.CommonDir {
		logger.Printf("warning: hooks will not find this daemon: git says the repository is %s, but the hooks' own lookup from %s gives %q (%v)",
			repo.CommonDir, opts.Dir, hookRepo.CommonDir, err)
	}
	err = s.serve(ctx, cfg)
	// In this order: remove the socket, release the lock (a new daemon may
	// start from here on), then tell clients waiting on shutdown that the
	// daemon has stopped. The deferred calls repeat the first two harmlessly.
	os.Remove(paths.Socket)
	lock.Close()
	if err != nil {
		logger.Printf("stopped: %v", err)
	} else {
		logger.Printf("stopped")
	}
	s.closeWaiters()
	return err
}

func alreadyRunning(repo Repo, paths Paths) error {
	if c, err := Dial(paths.Socket, time.Second); err == nil {
		defer c.Close()
		if p, err := c.Ping(); err == nil {
			return fmt.Errorf("%w for %s (pid %d)", ErrAlreadyRunning, repo.Root, p.PID)
		}
	}
	return fmt.Errorf("%w for %s", ErrAlreadyRunning, repo.Root)
}

// serve runs the engine and the socket until ctx is cancelled, a client
// asks to stop, or the engine fails, then stops both.
func (s *server) serve(ctx context.Context, cfg watcher.Config) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Claims from the log first, so the agents' first snapshots find them.
	s.claimsLog = claims.Log{Git: s.opts.Git, Dir: s.opts.Dir}
	if commit, loaded, err := s.claimsLog.Read(ctx); err != nil {
		s.store.claimsUnreadable(err)
		s.log.Printf("claims: %v; claims are kept in memory only until the daemon restarts", err)
	} else if commit != "" {
		s.store.loadClaims(commit, loaded)
		s.log.Printf("claims: read %d from %s at %s", len(loaded), claims.Ref, short(commit))
	}
	dirty := make(chan struct{}, 1)
	s.store.notify = func() {
		select {
		case dirty <- struct{}{}:
		default: // a wake-up is already waiting
		}
	}
	stopWriter, writerDone := make(chan struct{}), make(chan struct{})
	go func() { defer close(writerDone); s.writeClaims(dirty, stopWriter) }()

	engine := watcher.NewEngine(s.opts.Git, s.opts.Dir, cfg)
	if s.opts.wrapCheck != nil {
		engine.WrapCheck(s.opts.wrapCheck)
	}
	s.store.refresh = engine.Refresh // set before any request is served
	s.store.sweep = make(chan struct{}, 1)
	go s.store.runMarkSweeper(ctx, s.opts.Git)
	engineErr := make(chan error, 1)
	go func() { engineErr <- engine.Run(ctx) }()

	ready := make(chan struct{})
	drained := make(chan struct{})
	go func() { // the store drains every result at once, so the engine never waits
		defer close(drained)
		readyOnce := sync.Once{}
		for r := range engine.Results() {
			s.store.apply(r)
			if r.Kind == watcher.ResultReady {
				readyOnce.Do(func() { close(ready) })
			}
			if s.opts.Results != nil {
				fmt.Fprintln(s.opts.Results, r.String())
			}
		}
	}()

	s.wg.Add(1)
	go func() { defer s.wg.Done(); s.accept() }()
	if s.opts.Ready != nil {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			timeout := s.opts.readyTimeout
			if timeout == 0 {
				timeout = readyTimeout
			}
			t := time.NewTimer(timeout)
			defer t.Stop()
			select {
			case <-ready:
			case <-t.C:
			case <-ctx.Done():
				return
			}
			s.opts.Ready(s.store.ping())
		}()
	}

	var err error
	select {
	case <-ctx.Done():
	case <-s.shutdown:
	case err = <-engineErr:
		engineErr <- err
	}
	cancel()
	s.ln.Close() // ends accept
	err = <-engineErr
	<-drained
	s.mu.Lock()
	s.closing = true
	for c := range s.conns {
		c.Close() // ends each connection's reads
	}
	s.mu.Unlock()
	s.wg.Wait()
	// Nothing changes the claims from here on: write the last batch
	// before the lock is released, so the next daemon reads it.
	close(stopWriter)
	<-writerDone
	s.flushClaims()
	return err
}

// writeClaims writes pending claim events to the log, at most once every
// claimsDelay: a wake-up starts the wait, and everything that changed
// meanwhile goes into one commit. A failed write is tried again after
// another wait.
func (s *server) writeClaims(dirty, stop <-chan struct{}) {
	delay := s.opts.claimsDelay
	if delay == 0 {
		delay = claimsDelay
	}
	var due <-chan time.Time
	for {
		select {
		case <-dirty:
			if due == nil {
				due = time.After(delay)
			}
		case <-due:
			due = nil
			if !s.flushClaims() {
				due = time.After(delay)
			}
		case <-stop:
			return
		}
	}
}

// flushClaims writes the pending claim events in one commit. If something
// else moved the ref, it reads the log again, applies the events on top
// and tries again. It reports false if the events are still pending.
func (s *server) flushClaims() bool {
	ctx := context.Background() // also at shutdown, when serve's context is done
	for attempt := 1; ; attempt++ {
		batch, live, old, ok := s.store.takeClaims()
		if !ok {
			return true
		}
		commit, err := s.claimsLog.Write(ctx, old, live, batch, time.Now())
		if err == nil {
			s.store.claimsWritten(commit, time.Now())
			s.log.Printf("claims: wrote %d %s, %d live, to %s at %s", len(batch), plural(len(batch), "event", "events"), len(live), claims.Ref, short(commit))
			return true
		}
		if errors.Is(err, claims.ErrMoved) && attempt < claimsAttempts {
			var theirs []claims.Claim
			if old, theirs, err = s.claimsLog.Read(ctx); err == nil {
				s.store.rebaseClaims(old, theirs, batch, time.Now())
				s.log.Printf("claims: %s was moved by something else, to %s; applying this daemon's events on top", claims.Ref, short(old))
				continue
			}
		}
		s.store.claimsFailed(batch, err)
		s.log.Printf("claims: not written, trying again shortly: %v", err)
		return false
	}
}

func short(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func (s *server) accept() {
	for {
		conn, err := s.ln.AcceptUnix()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			s.log.Printf("accept: %v", err)
			time.Sleep(50 * time.Millisecond) // for example, out of file descriptors: back off
			continue
		}
		if uid, known, err := peerUID(conn); err != nil || known && uid != s.allowUID {
			if err != nil {
				s.log.Printf("refused a connection: cannot read its user: %v", err)
			} else {
				s.log.Printf("refused a connection from user %d", uid)
			}
			conn.Close()
			continue
		}
		s.mu.Lock()
		if s.closing {
			s.mu.Unlock()
			conn.Close()
			return
		}
		s.conns[conn] = true
		s.mu.Unlock()
		s.wg.Add(1)
		go func() { defer s.wg.Done(); s.handleConn(conn) }()
	}
}

// handleConn answers requests on one connection, one line each.
func (s *server) handleConn(conn *net.UnixConn) {
	keep := false
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		if keep {
			s.waiters = append(s.waiters, conn)
		}
		s.mu.Unlock()
		if !keep {
			conn.Close()
		}
	}()
	r := bufio.NewReaderSize(conn, maxRequestBytes)
	for {
		conn.SetReadDeadline(time.Now().Add(idleTimeout))
		line, err := r.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			s.write(conn, Response{V: ProtocolVersion, Error: &Error{Code: CodeBadRequest,
				Message: fmt.Sprintf("request longer than %d bytes", maxRequestBytes)}})
			return
		}
		if err != nil {
			return // closed, idle, or a last line without a newline
		}
		start := time.Now()
		resp := s.handle(line)
		data, ok := s.encode(resp)
		if !ok {
			return
		}
		if resp.Type == TypeCheckEdit || resp.Type == TypeAgentEvent {
			// Counted before the answer goes out, so a client that has
			// its answer always finds the call in status.
			s.store.hooks.record(time.Since(start))
		}
		if !s.send(conn, data) {
			return
		}
		if resp.Type == TypeShutdown && resp.OK {
			keep = true
			s.shutdownOnce.Do(func() { close(s.shutdown) })
			return
		}
	}
}

func (s *server) write(conn net.Conn, resp Response) bool {
	data, ok := s.encode(resp)
	return ok && s.send(conn, data)
}

// encode returns resp as one line.
func (s *server) encode(resp Response) ([]byte, bool) {
	data, err := json.Marshal(resp)
	if err != nil {
		s.log.Printf("encoding a response: %v", err)
		return nil, false
	}
	return append(data, '\n'), true
}

func (s *server) send(conn net.Conn, line []byte) bool {
	conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	_, err := conn.Write(line)
	return err == nil
}

// handle answers one request from memory.
func (s *server) handle(line []byte) Response {
	var req Request
	resp := Response{V: ProtocolVersion}
	if err := json.Unmarshal(line, &req); err != nil {
		resp.Error = &Error{Code: CodeBadRequest, Message: "not a JSON request: " + err.Error()}
		return resp
	}
	resp.ID, resp.Type = req.ID, req.Type
	switch {
	case req.V == 0:
		resp.Error = &Error{Code: CodeBadRequest, Message: "missing protocol version \"v\""}
		return resp
	case req.V > ProtocolVersion:
		resp.Error = &Error{Code: CodeUnsupportedVersion,
			Message: fmt.Sprintf("this daemon speaks protocol version %d, not %d", ProtocolVersion, req.V)}
		return resp
	}
	switch req.Type {
	case TypePing:
		p := s.store.ping()
		resp.Ping = &p
	case TypeStatus:
		st := s.store.status(time.Now())
		resp.Status = &st
	case TypeCheckEdit:
		if req.CheckEdit == nil {
			resp.Error = &Error{Code: CodeBadRequest, Message: "check_edit request has no \"check_edit\" field"}
			return resp
		}
		ans, recs := s.store.checkEditOrReads(*req.CheckEdit, time.Now())
		for _, rec := range recs {
			s.log.Print(rec)
		}
		resp.CheckEdit = &ans
	case TypeAgentEvent:
		if req.AgentEvent == nil {
			resp.Error = &Error{Code: CodeBadRequest, Message: "agent_event request has no \"agent_event\" field"}
			return resp
		}
		ans := s.store.agentEvent(*req.AgentEvent, time.Now())
		resp.AgentEvent = &ans
	case TypeWhoOwns:
		if req.WhoOwns == nil {
			resp.Error = &Error{Code: CodeBadRequest, Message: "who_owns request has no \"who_owns\" field"}
			return resp
		}
		ans := s.store.whoOwns(*req.WhoOwns)
		resp.WhoOwns = &ans
	case TypePeers:
		if req.Peers == nil {
			resp.Error = &Error{Code: CodeBadRequest, Message: "peers request has no \"peers\" field"}
			return resp
		}
		ans := s.store.peers(*req.Peers, time.Now())
		resp.Peers = &ans
	case TypeReportDone:
		if req.ReportDone == nil {
			resp.Error = &Error{Code: CodeBadRequest, Message: "report_done request has no \"report_done\" field"}
			return resp
		}
		ans, rerr := s.store.reportDone(*req.ReportDone, time.Now())
		if rerr != nil {
			resp.Error = rerr
			return resp
		}
		resp.ReportDone = &ans
	case TypeClaim:
		if req.Claim == nil {
			resp.Error = &Error{Code: CodeBadRequest, Message: "claim request has no \"claim\" field"}
			return resp
		}
		ans, cerr := s.store.claim(*req.Claim, time.Now())
		if cerr != nil {
			resp.Error = cerr
			return resp
		}
		resp.Claim = &ans
	case TypeShutdown:
	default:
		resp.Error = &Error{Code: CodeUnknownType, Message: fmt.Sprintf("unknown request type %q", req.Type)}
		return resp
	}
	resp.OK = true
	return resp
}

// closeWaiters closes the connections of clients that asked the daemon to
// stop, telling them it has.
func (s *server) closeWaiters() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.waiters {
		c.Close()
	}
	s.waiters = nil
}
