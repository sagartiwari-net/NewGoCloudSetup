package main

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestSameUsernameIsBilledPerWebsite(t *testing.T) {
	db := limitTestDB(t)
	// The same file on two websites must count on both.
	for _, c := range [][2]string{{"limit-a", "photo-one.zip"}, {"limit-a", "photo-two.zip"}, {"limit-b", "photo-one.zip"}} {
		r := limitTestRequest(c[0], "/")
		recordEnvatoDownload(envatoSessionUsername(r), envatoSessionWebsite(r), c[1], c[1])
	}
	a, b, eventsA, eventsB := limitTestUsed(t, db)
	if a != 2 || b != 1 || eventsA != 2 || eventsB != 1 {
		t.Fatalf("used A=%d B=%d events A=%d B=%d, want 2 1 2 1", a, b, eventsA, eventsB)
	}
}

// The widget reads the limit, a download is counted, then the widget saves what it read: the download must stay.
func TestWidgetRefreshKeepsNewDownload(t *testing.T) {
	db := limitTestDB(t)
	if _, err := db.Exec(`UPDATE user_meters SET is_custom=0 WHERE user_id=9201`); err != nil {
		t.Fatal(err)
	}
	stale := envatoPanelLimitView("test", 9101)
	recordEnvatoDownload("test", 9101, "race-one.zip", "race-one.zip")
	syncEnvatoPanelUser("test", 9101, stale)
	if a, _, events, _ := limitTestUsed(t, db); a != 1 || events != 1 {
		t.Fatalf("used=%d events=%d, want 1 1", a, events)
	}
	// A reset in the panel must not be undone by an old view either.
	stale = envatoPanelLimitView("test", 9101)
	if _, err := db.Exec(`UPDATE user_meters SET used=0 WHERE user_id=9201`); err != nil {
		t.Fatal(err)
	}
	syncEnvatoPanelUser("test", 9101, stale)
	if a, _, _, _ := limitTestUsed(t, db); a != 0 {
		t.Fatalf("used=%d after reset, want 0", a)
	}
}

// Downloads are counted while the widget keeps refreshing: every one of them must stay counted.
func TestDownloadsDuringWidgetRefresh(t *testing.T) {
	db := limitTestDB(t)
	if _, err := db.Exec(`UPDATE user_meters SET is_custom=0 WHERE user_id=9201`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE websites SET default_limits_json='{"download":100}' WHERE id=9101`); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var tabs sync.WaitGroup
	for range 6 {
		tabs.Add(1)
		go func() {
			defer tabs.Done()
			for {
				select {
				case <-stop:
					return
				default:
					syncEnvatoPanelUser("test", 9101, envatoPanelLimitView("test", 9101))
				}
			}
		}()
	}
	run := time.Now().UnixNano() // the same file within 60 seconds counts once
	const n = 60
	for i := range n {
		name := fmt.Sprintf("busy-%d-%d.zip", run, i)
		recordEnvatoDownload("test", 9101, name, name)
	}
	close(stop)
	tabs.Wait()
	if a, _, events, _ := limitTestUsed(t, db); a != n || events != n {
		t.Fatalf("used=%d events=%d, want %d", a, events, n)
	}
}
