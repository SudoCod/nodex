package engine

import (
	"fmt"
	"sync"
	"time"
)

// Line is one entry in the activity log shown in the dashboard console.
type Line struct {
	ID int64     `json:"id"`
	At time.Time `json:"at"`
	// Op is the operation: agent, refresh, dns, sweep, probe, mdns, ssdp, upnp.
	Op string `json:"op"`
	// Level is info, detail (high-volume, e.g. single probes), ok or warn.
	Level string `json:"level"`
	Text  string `json:"text"`
	// Sent is how many packets or requests this step put on the network.
	Sent int `json:"sent,omitempty"`
}

// activityLog keeps the most recent lines in memory for the console.
type activityLog struct {
	mu    sync.Mutex
	lines []Line
	next  int64
	max   int
}

func newActivityLog(max int) *activityLog { return &activityLog{max: max} }

func (a *activityLog) add(l Line) Line {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.next++
	l.ID = a.next
	if l.At.IsZero() {
		l.At = time.Now()
	}
	a.lines = append(a.lines, l)
	if len(a.lines) > a.max {
		a.lines = append(a.lines[:0:0], a.lines[len(a.lines)-a.max:]...)
	}
	return l
}

func (a *activityLog) since(id int64) []Line {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]Line, 0, len(a.lines))
	for _, l := range a.lines {
		if l.ID > id {
			out = append(out, l)
		}
	}
	return out
}

// Activity returns console lines with an ID greater than after.
func (e *Engine) Activity(after int64) []Line { return e.activity.since(after) }

// traceState records a line only when key differs from the last key for
// this op, so steady states ("waiting for your decision") appear once.
func (e *Engine) traceState(op, key, level, format string, args ...any) {
	e.mu.Lock()
	if e.lastState == nil {
		e.lastState = map[string]string{}
	}
	same := e.lastState[op] == key
	e.lastState[op] = key
	e.mu.Unlock()
	if !same {
		e.trace(op, level, 0, format, args...)
	}
}

// trace records what the engine is doing for the activity console and
// streams it to connected dashboards.
func (e *Engine) trace(op, level string, sent int, format string, args ...any) {
	l := e.activity.add(Line{Op: op, Level: level, Sent: sent, Text: fmt.Sprintf(format, args...)})
	e.hub.Publish(Message{Type: "activity", Line: &l, At: l.At})
}
