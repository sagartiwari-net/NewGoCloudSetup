package main

import (
	"crypto/sha256"
	"encoding/json"
	"sync"
)

// Coursera renews login cookies while an account is in use. The renewed values belong to that account only:
// shared, one account's login would reach the users of another account or website.
type accountState struct {
	id     int
	cookie [32]byte // the saved cookie these values were renewed from
}

type accountValues struct {
	cookie   [32]byte
	renewed  map[string]string
	apiToken string
	apiUID   string
}

var accountValuesByID = struct {
	sync.Mutex
	m map[int]*accountValues
}{m: map[int]*accountValues{}}

// accountStateFor starts afresh when another cookie was saved for the account.
// Account 0 (a visitor without an account) never gets any values.
func accountStateFor(id int, savedCookie string) accountState {
	// A browser export is turned into a header in a different order every time; JSON sorts the names.
	names, _ := json.Marshal(cookieHeaderToMap(savedCookie))
	st := accountState{id: id, cookie: sha256.Sum256(names)}
	if id <= 0 {
		return st
	}
	accountValuesByID.Lock()
	defer accountValuesByID.Unlock()
	if v := accountValuesByID.m[id]; v == nil || v.cookie != st.cookie {
		accountValuesByID.m[id] = &accountValues{cookie: st.cookie, renewed: map[string]string{}}
	}
	return st
}

// with runs fn on the account's values. An answer to a request that was sent with an older saved cookie is ignored.
func (st accountState) with(fn func(*accountValues)) {
	accountValuesByID.Lock()
	defer accountValuesByID.Unlock()
	if v := accountValuesByID.m[st.id]; v != nil && v.cookie == st.cookie {
		fn(v)
	}
}
