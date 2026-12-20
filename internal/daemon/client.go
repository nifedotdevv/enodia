package daemon

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"strconv"
	"syscall"
	"time"
)

// ErrNotRunning means no daemon answers on the socket.
var ErrNotRunning = errors.New("enodia is not running for this repository")

// Client talks to a daemon over its socket.
type Client struct {
	conn    net.Conn
	r       *bufio.Reader
	timeout time.Duration
	next    int
}

// Dial connects to the daemon's socket. timeout bounds the connection and
// each later request. It returns ErrNotRunning if nothing is listening.
func Dial(socket string, timeout time.Duration) (*Client, error) {
	d := net.Dialer{Timeout: timeout}
	conn, err := d.Dial("unix", socket)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
			return nil, ErrNotRunning
		}
		return nil, err
	}
	return &Client{conn: conn, r: bufio.NewReader(conn), timeout: timeout}, nil
}

// Close closes the connection.
func (c *Client) Close() error { return c.conn.Close() }

// Do sends one request and returns the daemon's response. A failed
// request returns the response and its *Error.
func (c *Client) Do(req Request) (Response, error) {
	if req.V == 0 {
		req.V = ProtocolVersion
	}
	if req.ID == "" {
		c.next++
		req.ID = strconv.Itoa(c.next)
	}
	data, err := json.Marshal(req)
	if err != nil {
		return Response{}, err
	}
	c.conn.SetDeadline(time.Now().Add(c.timeout))
	if _, err := c.conn.Write(append(data, '\n')); err != nil {
		return Response{}, err
	}
	line, err := c.r.ReadBytes('\n')
	if err != nil {
		if errors.Is(err, io.EOF) {
			return Response{}, fmt.Errorf("the daemon closed the connection: %w", err)
		}
		return Response{}, err
	}
	var resp Response
	if err := json.Unmarshal(line, &resp); err != nil {
		return Response{}, fmt.Errorf("reading the daemon's response: %w", err)
	}
	if !resp.OK {
		if resp.Error == nil {
			resp.Error = &Error{Code: "unknown", Message: "request failed"}
		}
		return resp, resp.Error
	}
	return resp, nil
}

// Ping asks which daemon is running.
func (c *Client) Ping() (Ping, error) {
	resp, err := c.Do(Request{Type: TypePing})
	if err != nil {
		return Ping{}, err
	}
	if resp.Ping == nil {
		return Ping{}, errors.New("ping response has no ping")
	}
	return *resp.Ping, nil
}

// Status asks for the full picture.
func (c *Client) Status() (Status, error) {
	resp, err := c.Do(Request{Type: TypeStatus})
	if err != nil {
		return Status{}, err
	}
	if resp.Status == nil {
		return Status{}, errors.New("status response has no status")
	}
	return *resp.Status, nil
}

// CheckEdit asks, for a hook, which agent is calling and what is known
// about its file.
func (c *Client) CheckEdit(req CheckEditRequest) (CheckEdit, error) {
	resp, err := c.Do(Request{Type: TypeCheckEdit, CheckEdit: &req})
	if err != nil {
		return CheckEdit{}, err
	}
	if resp.CheckEdit == nil {
		return CheckEdit{}, errors.New("check_edit response has no check_edit")
	}
	return *resp.CheckEdit, nil
}

// AgentEvent tells the daemon what an agent did (agent_event).
func (c *Client) AgentEvent(req AgentEventRequest) (AgentEvent, error) {
	resp, err := c.Do(Request{Type: TypeAgentEvent, AgentEvent: &req})
	if err != nil {
		return AgentEvent{}, err
	}
	if resp.AgentEvent == nil {
		return AgentEvent{}, errors.New("agent_event response has no agent_event")
	}
	return *resp.AgentEvent, nil
}

// WhoOwns asks about one file (who_owns).
func (c *Client) WhoOwns(req WhoOwnsRequest) (WhoOwns, error) {
	resp, err := c.Do(Request{Type: TypeWhoOwns, WhoOwns: &req})
	if err != nil {
		return WhoOwns{}, err
	}
	if resp.WhoOwns == nil {
		return WhoOwns{}, errors.New("who_owns response has no who_owns")
	}
	return *resp.WhoOwns, nil
}

// Peers asks who else is working (peers).
func (c *Client) Peers(req PeersRequest) (Peers, error) {
	resp, err := c.Do(Request{Type: TypePeers, Peers: &req})
	if err != nil {
		return Peers{}, err
	}
	if resp.Peers == nil {
		return Peers{}, errors.New("peers response has no peers")
	}
	return *resp.Peers, nil
}

// ReportDone says the caller has finished (report_done). A folder in no
// agent's worktree, with no hook record, gets an *Error with CodeNotAgent.
func (c *Client) ReportDone(req ReportDoneRequest) (ReportDone, error) {
	resp, err := c.Do(Request{Type: TypeReportDone, ReportDone: &req})
	if err != nil {
		return ReportDone{}, err
	}
	if resp.ReportDone == nil {
		return ReportDone{}, errors.New("report_done response has no report_done")
	}
	return *resp.ReportDone, nil
}

// Claim claims files for the agent whose worktree holds req.Cwd, or
// releases them. A folder in no agent's worktree gets an *Error with
// CodeNotAgent.
func (c *Client) Claim(req ClaimRequest) (Claim, error) {
	resp, err := c.Do(Request{Type: TypeClaim, Claim: &req})
	if err != nil {
		return Claim{}, err
	}
	if resp.Claim == nil {
		return Claim{}, errors.New("claim response has no claim")
	}
	return *resp.Claim, nil
}

// Shutdown asks the daemon to stop and waits, up to wait, until it has:
// the daemon closes this connection only after removing its socket and
// releasing its lock.
func (c *Client) Shutdown(wait time.Duration) error {
	if _, err := c.Do(Request{Type: TypeShutdown}); err != nil {
		return err
	}
	c.conn.SetDeadline(time.Now().Add(wait))
	if _, err := c.r.ReadByte(); errors.Is(err, io.EOF) {
		return nil
	} else if err != nil {
		return fmt.Errorf("waiting for the daemon to stop: %w", err)
	}
	return errors.New("unexpected data from the daemon after shutdown")
}
