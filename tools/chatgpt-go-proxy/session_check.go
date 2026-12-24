package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Every request of a page needs to know that the account is still signed in.
// Asking ChatGPT each time made one page load wait for dozens of extra round
// trips, so the answer is kept and renewed in the background.
const (
	sessionCheckFresh  = time.Minute      // used as it is
	sessionCheckStale  = 5 * time.Minute  // still used, while a new check runs
	sessionCheckFailed = 10 * time.Second // a signed-out account is asked again soon
)

type sessionCheck struct {
	mu      sync.Mutex // held while ChatGPT is being asked
	state   sync.Mutex
	ok      bool
	reason  string
	at      time.Time
	pending bool
}

var sessionChecks = struct {
	sync.Mutex
	byAccount map[[32]byte]*sessionCheck
}{byAccount: map[[32]byte]*sessionCheck{}}

// A new cookie, user agent or proxy is a new entry, so a repaired account works at once.
func sessionCheckFor(acc ToolAccount) *sessionCheck {
	key := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%s\x00%s\x00%s", acc.ID, acc.Cookie, acc.UserAgent, acc.Proxy)))
	sessionChecks.Lock()
	defer sessionChecks.Unlock()
	if c := sessionChecks.byAccount[key]; c != nil {
		return c
	}
	for k, c := range sessionChecks.byAccount {
		if _, _, at := c.read(); !at.IsZero() && time.Since(at) > time.Hour {
			delete(sessionChecks.byAccount, k)
		}
	}
	c := &sessionCheck{}
	sessionChecks.byAccount[key] = c
	return c
}

func (c *sessionCheck) read() (bool, string, time.Time) {
	c.state.Lock()
	defer c.state.Unlock()
	return c.ok, c.reason, c.at
}

// ask returns an answer that is at most maxAge old. Requests that arrive together share one question.
func (c *sessionCheck) ask(cfg Config, acc ToolAccount, maxAge time.Duration) (bool, string) {
	asked := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if ok, reason, at := c.read(); !at.IsZero() && (at.After(asked) || time.Since(at) < maxAge) {
		return ok, reason
	}
	ok, reason := panelProbe(cfg, acc)
	c.state.Lock()
	c.ok, c.reason, c.at = ok, reason, time.Now()
	c.state.Unlock()
	return ok, reason
}

// sessionAlive is the quick check for the requests of an open page.
func sessionAlive(cfg Config, acc ToolAccount) (bool, string) {
	c := sessionCheckFor(acc)
	ok, reason, at := c.read()
	age := time.Since(at)
	switch {
	case at.IsZero():
		return c.ask(cfg, acc, sessionCheckFresh)
	case !ok:
		return c.ask(cfg, acc, sessionCheckFailed)
	case age < sessionCheckFresh:
		return ok, reason
	case age < sessionCheckStale:
		c.state.Lock()
		start := !c.pending
		c.pending = true
		c.state.Unlock()
		if start {
			go func() {
				c.ask(cfg, acc, sessionCheckFresh)
				c.state.Lock()
				c.pending = false
				c.state.Unlock()
			}()
		}
		return ok, reason
	}
	return c.ask(cfg, acc, sessionCheckFresh)
}

// sessionAliveWithin asks ChatGPT unless the last answer is younger than maxAge. 0 always asks.
func sessionAliveWithin(cfg Config, acc ToolAccount, maxAge time.Duration) (bool, string) {
	return sessionCheckFor(acc).ask(cfg, acc, maxAge)
}

var errAccountStillSignedIn = errors.New("the account is still signed in")

// switchNeedsProof is true for hints that only suggest a logout: one refused API call, or words seen on a
// page. ChatGPT also refuses calls the account's plan or role does not allow. The other causes were checked
// already, or are not about the login.
func switchNeedsProof(reason string) bool {
	return !strings.Contains(reason, "session_probe:") &&
		!strings.HasSuffix(reason, "html_failover:panel_login_wall") &&
		reason != "upstream_connection_error"
}
