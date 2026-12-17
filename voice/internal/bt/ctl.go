package bt

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Ctl sends one command to the root helper and returns its one reply.
type Ctl interface {
	Do(cmd string) (Reply, error)
}

// Reply is one line from BtCtl.
type Reply struct {
	OK      bool     `json:"ok"`
	Error   string   `json:"error,omitempty"`
	Devices []Device `json:"devices,omitempty"`
	Scan    int      `json:"scan,omitempty"`
	Name    string   `json:"name,omitempty"`
}

var (
	helperTimeout = 5 * time.Second
	helperBackoff = time.Second
)

var errDown = errors.New("bt helper not running")

// Helper runs btctl.sh and keeps it running: a process that exits or stops
// answering is replaced after a short pause, and OnRestart's func is called once
// the new one is up.
type Helper struct {
	argv    []string
	done    chan struct{}
	stopped chan struct{}
	quit    sync.Once

	do sync.Mutex // one command at a time

	mu        sync.Mutex
	cur       *proc
	onRestart func()
}

type proc struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	lines  chan string
	exited chan struct{}
}

// NewHelper starts the helper process argv and supervises it until Close.
func NewHelper(argv []string) *Helper {
	h := &Helper{argv: argv, done: make(chan struct{}), stopped: make(chan struct{})}
	p, err := h.start()
	if err != nil {
		log.Printf("bt: helper: %v", err)
	}
	go h.supervise(p)
	return h
}

// OnRestart names who is told that a new process replaced one that went away.
func (h *Helper) OnRestart(f func()) {
	h.mu.Lock()
	h.onRestart = f
	h.mu.Unlock()
}

// Close stops the process and the supervision and waits for both.
func (h *Helper) Close() {
	h.quit.Do(func() { close(h.done) })
	<-h.stopped
}

func (h *Helper) start() (*proc, error) {
	c := exec.Command(h.argv[0], h.argv[1:]...)
	c.Stderr = os.Stderr
	in, err := c.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := c.Start(); err != nil {
		return nil, err
	}
	p := &proc{cmd: c, stdin: in, lines: make(chan string, 16), exited: make(chan struct{})}
	go func() {
		s := bufio.NewScanner(out)
		for s.Scan() {
			if line := strings.TrimSpace(s.Text()); line != "" {
				select {
				case p.lines <- line:
				default: // nobody asked: a late reply, dropped
				}
			}
		}
		c.Wait()
		close(p.exited)
	}()
	h.mu.Lock()
	h.cur = p
	h.mu.Unlock()
	return p, nil
}

func (h *Helper) supervise(p *proc) {
	defer close(h.stopped)
	for {
		if p != nil {
			select {
			case <-p.exited:
				log.Printf("bt: helper exited: %v", p.cmd.ProcessState)
			case <-h.done:
				p.cmd.Process.Kill()
				<-p.exited
				return
			}
			h.mu.Lock()
			h.cur = nil
			h.mu.Unlock()
		}
		select {
		case <-time.After(helperBackoff):
		case <-h.done:
			return
		}
		var err error
		if p, err = h.start(); err != nil {
			log.Printf("bt: helper: %v", err)
			continue
		}
		h.mu.Lock()
		f := h.onRestart
		h.mu.Unlock()
		if f != nil {
			f()
		}
	}
}

// Do sends cmd and waits for its reply. A helper that does not answer in time is
// killed, so the next reply cannot be taken for this one's.
func (h *Helper) Do(cmd string) (Reply, error) {
	if strings.ContainsAny(cmd, "\r\n") {
		return Reply{}, fmt.Errorf("bt: bad command %q", cmd)
	}
	h.do.Lock()
	defer h.do.Unlock()
	h.mu.Lock()
	p := h.cur
	h.mu.Unlock()
	if p == nil {
		return Reply{}, errDown
	}
	for len(p.lines) > 0 {
		<-p.lines
	}
	if _, err := io.WriteString(p.stdin, cmd+"\n"); err != nil {
		return Reply{}, err
	}
	t := time.NewTimer(helperTimeout)
	defer t.Stop()
	var line string
	select {
	case line = <-p.lines:
	case <-p.exited:
		select {
		case line = <-p.lines:
		default:
			return Reply{}, errDown
		}
	case <-t.C:
		p.cmd.Process.Kill()
		return Reply{}, fmt.Errorf("bt: helper did not answer %q", verb(cmd))
	}
	var r Reply
	if err := json.Unmarshal([]byte(line), &r); err != nil {
		return Reply{}, fmt.Errorf("bt: helper reply: %w", err)
	}
	return r, nil
}

// verb is the command without its arguments, for logs.
func verb(cmd string) string {
	v, _, _ := strings.Cut(cmd, " ")
	return v
}
