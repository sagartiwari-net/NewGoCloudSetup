package main

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"panel-api/automation"
)

// Reseller view of automation: only jobs that target a website assigned to them, and only three
// actions (update the saved login, run, read logs). Creating, deleting, timers, stored cookies and
// other settings stay on the master-only /api/automation routes.

const myAutomationRunGap = time.Minute

const myAutomationCookie = "This tool has no password login. Update its cookie in Mapped Accounts."

type myAutomationJob struct {
	ID, CredentialID, WebsiteID           int
	Enabled, Running, Queued              bool
	HasPassword, HasTOTP                  bool
	Provider, Site, Domain, Kind          string
	Account                               string
	Username, LastRun, LastResult, Reason string
}

const myAutomationFrom = ` FROM automation_jobs j
	JOIN websites w ON w.id=j.target_website_id
	LEFT JOIN automation_credentials c ON c.id=j.credential_id
	WHERE COALESCE(j.job_kind,'tool')<>'session' AND COALESCE(w.kind,'')<>'recloud_pool' AND `

func (s *server) myAutomationJobs(op operator, jobID int) ([]myAutomationJob, error) {
	where, args := s.scope(op, "j.target_website_id")
	if jobID > 0 {
		where += " AND j.id=?"
		args = append(args, jobID)
	}
	rows, err := s.db.Query(`SELECT j.id, j.credential_id, j.target_website_id, j.enabled, COALESCE(j.running,0),
		CASE WHEN j.run_requested=1 OR j.queued_cause<>'' THEN 1 ELSE 0 END,
		CASE WHEN TRIM(COALESCE(c.password_enc,''))='' THEN 0 ELSE 1 END,
		CASE WHEN TRIM(COALESCE(c.totp_enc,''))='' THEN 0 ELSE 1 END,
		j.provider, w.name, w.domain, COALESCE(w.kind,''), COALESCE(c.name,''), COALESCE(c.username,''), j.last_run_at, j.last_result, j.last_reason`+
		myAutomationFrom+where+` ORDER BY w.name, COALESCE(c.name,''), j.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := []myAutomationJob{}
	for rows.Next() {
		var j myAutomationJob
		var enabled, running, queued, password, totp int
		if err := rows.Scan(&j.ID, &j.CredentialID, &j.WebsiteID, &enabled, &running, &queued, &password, &totp,
			&j.Provider, &j.Site, &j.Domain, &j.Kind, &j.Account, &j.Username, &j.LastRun, &j.LastResult, &j.Reason); err != nil {
			return nil, err
		}
		j.Enabled, j.Running, j.Queued = enabled == 1, running == 1, queued == 1
		j.HasPassword, j.HasTOTP = password == 1, totp == 1
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

// myAutomationLock says why this operator may not change the login of a job ("" = allowed).
// Websites the admin pooled behind this tool (cookie links, extra websites of the job) do not lock it:
// they keep following and get the new cookie, and the operator is never told about them.
// A login that another job uses is locked, or every reseller on it could change it for the rest.
func (s *server) myAutomationLock(op operator, job myAutomationJob) string {
	const managed = "This login is managed by the admin."
	if job.CredentialID <= 0 || job.Kind != "" {
		return managed
	}
	if job.Provider == "ahrefs" || job.Provider == "sellthetrend" {
		return myAutomationCookie
	}
	if op.Role == "master" {
		return ""
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM automation_jobs j LEFT JOIN websites w ON w.id=j.target_website_id
		WHERE j.credential_id=? AND (COALESCE(j.job_kind,'tool')='session' OR w.id IS NULL OR COALESCE(w.kind,'')<>''
			OR j.target_website_id NOT IN (SELECT website_id FROM operator_websites WHERE operator_id=?))`, job.CredentialID, op.ID).Scan(&n); err != nil || n > 0 {
		return managed
	}
	return ""
}

// myAutomationMessage keeps names of other websites and supplier hosts out of the reseller view.
func myAutomationMessage(message string, failed bool, siteKind string) string {
	message, _, _ = strings.Cut(message, ";")
	message = strings.TrimSpace(message)
	switch {
	case strings.HasPrefix(message, "could not refresh "):
		return "could not refresh a linked tool"
	case strings.HasPrefix(message, "wrote cookie to "):
		return "login saved to the tool"
	case failed && siteKind != "":
		return "login did not work, contact the admin"
	}
	return message
}

func (s *server) listMyAutomation(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	s.ensureAutomationTables()
	jobs, err := s.myAutomationJobs(op, 0)
	if err != nil {
		writeErr(w, 500, "Could not load automation")
		return
	}
	items := []any{}
	for _, job := range jobs {
		lock := s.myAutomationLock(op, job)
		item := map[string]any{
			"id": job.ID, "tool": job.Site, "domain": job.Domain,
			"enabled": job.Enabled, "running": job.Running || job.Queued,
			"last_run_at": job.LastRun, "last_result": job.LastResult,
			"last_reason": myAutomationMessage(job.Reason, job.LastResult == "failed", job.Kind),
			"can_edit":    lock == "", "lock_reason": lock, "cookie_only": lock == myAutomationCookie,
			"account":  "",
			"username": "", "has_password": false, "has_totp": false, "needs_email": false,
		}
		if lock == "" || lock == myAutomationCookie {
			item["account"] = job.Account
		}
		if lock == "" {
			item["username"], item["has_password"], item["has_totp"] = job.Username, job.HasPassword, job.HasTOTP
			item["needs_email"] = job.Provider == "chatgpt"
		}
		items = append(items, item)
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

// myAutomationJob loads one job of this operator. A job of someone else looks like a missing one.
func (s *server) myAutomationJob(w http.ResponseWriter, r *http.Request) (operator, myAutomationJob, bool) {
	op, ok := s.auth(w, r)
	if !ok {
		return op, myAutomationJob{}, false
	}
	s.ensureAutomationTables()
	id, _ := strconv.Atoi(r.PathValue("id"))
	if id > 0 {
		if jobs, err := s.myAutomationJobs(op, id); err == nil && len(jobs) == 1 {
			return op, jobs[0], true
		}
	}
	writeErr(w, 404, "Automation not found")
	return op, myAutomationJob{}, false
}

func (s *server) saveMyAutomationLogin(w http.ResponseWriter, r *http.Request) {
	op, job, ok := s.myAutomationJob(w, r)
	if !ok {
		return
	}
	if lock := s.myAutomationLock(op, job); lock != "" {
		writeErr(w, 403, lock)
		return
	}
	var body struct {
		Username  string `json:"username"`
		Password  string `json:"password"`
		TOTPKey   string `json:"totp_key"`
		ClearTOTP bool   `json:"clear_totp"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := readBody(r, &body); err != nil {
		writeErr(w, 400, "Invalid body")
		return
	}
	username := strings.TrimSpace(body.Username)
	changed := !strings.EqualFold(username, strings.TrimSpace(job.Username))
	hasPassword := strings.TrimSpace(body.Password) != ""
	switch {
	case username == "" || len(username) > 200:
		writeErr(w, 400, "Enter a username")
		return
	case job.Provider == "chatgpt" && !strings.Contains(username, "@"):
		writeErr(w, 400, "Enter the login email of the ChatGPT account")
		return
	case !hasPassword && (changed || !job.HasPassword):
		writeErr(w, 400, "Enter the password of this account")
		return
	}
	set, args := `username=?, updated_at=?`, []any{username, time.Now().UTC().Format(time.RFC3339)}
	if hasPassword {
		enc, err := encryptAutomation(body.Password)
		if err != nil {
			writeErr(w, 500, "Could not save the password")
			return
		}
		set, args = set+`, password_enc=?`, append(args, enc)
	}
	if strings.TrimSpace(body.TOTPKey) != "" {
		if _, err := automation.TOTP(body.TOTPKey, time.Now()); err != nil {
			writeErr(w, 400, "The 2FA key is not valid. Paste the Base32 key or the otpauth:// link.")
			return
		}
		enc, err := encryptAutomation(automation.CleanTOTPSecret(body.TOTPKey))
		if err != nil {
			writeErr(w, 500, "Could not save the 2FA key")
			return
		}
		set, args = set+`, totp_enc=?`, append(args, enc)
	} else if body.ClearTOTP || changed {
		// The old key belongs to the old account.
		set += `, totp_enc=''`
	}
	// A running login would write its old cookies back after the save.
	var running int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM automation_jobs WHERE credential_id=? AND running=1`, job.CredentialID).Scan(&running); err != nil || running > 0 {
		writeErr(w, 409, "This automation is running. Try again in a minute.")
		return
	}
	if _, err := s.db.Exec(`UPDATE automation_credentials SET `+set+` WHERE id=?`, append(args, job.CredentialID)...); err != nil {
		writeErr(w, 500, "Could not save the login")
		return
	}
	_, _ = s.db.Exec(`DELETE FROM automation_storage WHERE credential_id=?`, job.CredentialID)
	s.logMyAutomation(op, job, "login updated by ")
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *server) runMyAutomation(w http.ResponseWriter, r *http.Request) {
	op, job, ok := s.myAutomationJob(w, r)
	if !ok {
		return
	}
	if !job.Enabled {
		writeErr(w, 400, "This automation is turned off. Ask the admin to turn it on.")
		return
	}
	if at, err := time.Parse(time.RFC3339, job.LastRun); err == nil && time.Since(at) < myAutomationRunGap {
		writeErr(w, 429, "It just ran. Wait a minute and try again.")
		return
	}
	res, err := s.db.Exec(`UPDATE automation_jobs SET run_requested=1, updated_at=? WHERE id=? AND enabled=1 AND running=0 AND run_requested=0`,
		time.Now().UTC().Format(time.RFC3339), job.ID)
	if err != nil {
		writeErr(w, 500, "Could not start the automation")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeErr(w, 409, "This automation is already running.")
		return
	}
	s.logMyAutomation(op, job, "run requested by ")
	go s.runDueAutomationJobs()
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *server) logMyAutomation(op operator, job myAutomationJob, action string) {
	if row, ok := s.loadAutomationJob(job.ID); ok {
		s.writeAutomationLog(row, "info", action+op.Username, nil)
	}
}

func (s *server) listMyAutomationLogs(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	s.ensureAutomationTables()
	page, size, _ := pageQuery(r)
	// The account name of a job, so a reseller with several accounts of one tool can tell them apart.
	// It follows the same rule as the list: an admin-managed login stays unnamed.
	accounts := map[int]string{}
	if jobs, err := s.myAutomationJobs(op, 0); err == nil {
		for _, job := range jobs {
			if lock := s.myAutomationLock(op, job); lock == "" || lock == myAutomationCookie {
				accounts[job.ID] = job.Account
			}
		}
	}
	where, args := s.scope(op, "j.target_website_id")
	if jobID, _ := strconv.Atoi(r.URL.Query().Get("jobId")); jobID > 0 {
		where += " AND j.id=?"
		args = append(args, jobID)
	}
	if level := r.URL.Query().Get("level"); level == "info" || level == "error" {
		where += " AND l.level=?"
		args = append(args, level)
	}
	from := strings.Replace(myAutomationFrom, "WHERE", "JOIN automation_logs l ON l.job_id=j.id WHERE", 1) + where
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*)`+from, args...).Scan(&total); err != nil {
		writeErr(w, 500, "Could not load logs")
		return
	}
	page = clampPage(page, size, total)
	rows, err := s.db.Query(`SELECT l.id, l.created_at, j.id, w.name, COALESCE(w.kind,''), l.level, l.message`+from+
		` ORDER BY l.created_at DESC, l.id DESC LIMIT ? OFFSET ?`, append(args, size, (page-1)*size)...)
	if err != nil {
		writeErr(w, 500, "Could not load logs")
		return
	}
	defer rows.Close()
	items := []any{}
	for rows.Next() {
		var id, jobID int
		var created, site, kind, level, message string
		if rows.Scan(&id, &created, &jobID, &site, &kind, &level, &message) != nil {
			continue
		}
		items = append(items, map[string]any{"id": id, "created_at": created, "job_id": jobID, "tool": site,
			"account": accounts[jobID],
			"level":   level, "message": myAutomationMessage(message, level == "error", kind)})
	}
	s.writePage(w, page, size, total, items)
}
