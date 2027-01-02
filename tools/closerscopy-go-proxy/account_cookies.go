package main

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
)

// Several websites, and several accounts, share this process. The session and
// CSRF values ClosersCopy rotates are kept per account, so one account's login
// is never sent for another. A newly saved cookie starts from a clean state.
type accountCookieState struct {
	saved  string
	values map[string]string
}

var (
	accountCookieMu     sync.Mutex
	accountCookieStates = map[int]*accountCookieState{}
)

func savedCookieID(acc ToolAccount) string {
	sum := sha256.Sum256([]byte(acc.Cookie))
	return hex.EncodeToString(sum[:8])
}

func loadAccountCookie(acc ToolAccount, name string) (string, bool) {
	accountCookieMu.Lock()
	defer accountCookieMu.Unlock()
	st := accountCookieStates[acc.ID]
	if st == nil || st.saved != savedCookieID(acc) {
		return "", false
	}
	v, ok := st.values[name]
	return v, ok
}

func storeAccountCookie(acc ToolAccount, name, value string) {
	if acc.ID <= 0 {
		return
	}
	accountCookieMu.Lock()
	defer accountCookieMu.Unlock()
	saved := savedCookieID(acc)
	st := accountCookieStates[acc.ID]
	if st == nil || st.saved != saved {
		st = &accountCookieState{saved: saved, values: map[string]string{}}
		accountCookieStates[acc.ID] = st
	}
	st.values[name] = value
}
