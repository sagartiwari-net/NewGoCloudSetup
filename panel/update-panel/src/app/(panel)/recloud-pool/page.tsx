"use client"

import { useCallback, useEffect, useState } from "react"
import { Activity, AlertTriangle, CheckCircle2, Copy, Download, Pencil, Play, PlusIcon, RefreshCw, Trash2 } from "lucide-react"
import { toast } from "sonner"

import { useAuth } from "@/components/auth-provider"
import { ChoiceSelect } from "@/components/choice-select"
import { ConfirmDialog } from "@/components/confirm-dialog"
import { FormOverlay } from "@/components/form-overlay"
import { PageHeader } from "@/components/page-header"
import { Button } from "@/components/ui/button"
import { Card, CardContent } from "@/components/ui/card"
import { Field, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { Textarea } from "@/components/ui/textarea"
import {
  checkRecloudPoolSlots,
  deleteRecloudPoolSlot,
  fetchRecloudPoolSlotCookie,
  listRecloudPool,
  runRecloudPoolAllAutomation,
  runRecloudPoolSlotAutomation,
  saveRecloudPoolSlot,
  type RecloudPoolAutoJob,
  type RecloudPoolSlot,
} from "@/lib/api/client"

/** Run Auto only on rows that themselves have a linked job (purple Auto badge). */
function slotHasAutomation(row: RecloudPoolSlot) {
  return row.automation_job_id > 0
}

function formatIssueBadge(row: RecloudPoolSlot) {
  const err = (row.last_error || "").trim()
  const low = err.toLowerCase()
  if (!err && row.status === "healthy") return null
  if (low.includes("account blocked") || low.includes("authentication problem")) {
    return { tag: "Account Blocked", color: "bg-red-500/15 text-red-700 border-red-500/30", detail: err }
  }
  if (row.status === "refreshing") {
    return { tag: "Refreshing...", color: "bg-sky-500/15 text-sky-700 border-sky-500/30", detail: err || "Refreshing via automation" }
  }
  if (row.status === "cooldown" || low.includes("semrush logged out") || low.includes("cooldown")) {
    return { tag: "Logged Out (Auto-check 30s)", color: "bg-amber-500/15 text-amber-700 border-amber-500/30", detail: err || "Silent auto-check every 30s" }
  }
  if (low.includes("cookie expired") || low.includes("redirect") || low.includes("session expired") || low.includes("amember") || low.includes("protect/new-rewrite")) {
    return { tag: "Cookie Expired", color: "bg-red-500/10 text-red-700 border-red-500/25", detail: err }
  }
  if (low.includes("network") || low.includes("proxy") || low.includes("timeout") || low.includes("context canceled") || low.includes("dial tcp") || low.includes("no such host")) {
    return { tag: "Network Error", color: "bg-orange-500/15 text-orange-700 border-orange-500/30", detail: err }
  }
  if (!err) return null
  return { tag: "Error", color: "bg-muted text-muted-foreground border-border", detail: err }
}

export default function RecloudPoolPage() {
  const { session } = useAuth()
  const isMaster = session?.role === "master"
  const [items, setItems] = useState<RecloudPoolSlot[]>([])
  const [websites, setWebsites] = useState<{ id: number; name: string; domain: string }[]>([])
  const [autoJobs, setAutoJobs] = useState<RecloudPoolAutoJob[]>([])
  const [selectedWid, setSelectedWid] = useState<string>("all")
  const [activeTab, setActiveTab] = useState<"healthy" | "other">("healthy")
  const [loading, setLoading] = useState(true)

  // Editor overlay state
  const [open, setOpen] = useState(false)
  const [editId, setEditId] = useState<number | undefined>(undefined)
  const [wid, setWid] = useState<number>(0)
  const [label, setLabel] = useState("")
  const [upstreamUrl, setUpstreamUrl] = useState("")
  const [cookie, setCookie] = useState("")
  const [proxy, setProxy] = useState("")
  const [automationJobId, setAutomationJobId] = useState<string>("0")
  const [poolSourceId, setPoolSourceId] = useState<string>("0")
  const [status, setStatus] = useState("healthy")
  const [saving, setSaving] = useState(false)
  const [fetchingCookie, setFetchingCookie] = useState(false)

  // Action states
  const [checkingId, setCheckingId] = useState<number | null>(null)
  const [checkingAll, setCheckingAll] = useState(false)
  const [runningAutoId, setRunningAutoId] = useState<number | null>(null)
  const [runningAllAuto, setRunningAllAuto] = useState(false)
  const [deleteTarget, setDeleteTarget] = useState<RecloudPoolSlot | null>(null)
  const [deleting, setDeleting] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const res = await listRecloudPool(selectedWid)
      setItems(res.items || [])
      setWebsites(res.websites || [])
      setAutoJobs(res.automation_jobs || [])
      if (res.websites?.length) {
        setWid((prev) => (prev === 0 ? res.websites[0].id : prev))
      }
    } catch (e: unknown) {
      toast.error(e instanceof Error ? e.message : "Failed to load recloud pool")
    } finally {
      setLoading(false)
    }
  }, [selectedWid])

  useEffect(() => {
    load()
  }, [load])

  const openAdd = () => {
    setEditId(undefined)
    setWid(selectedWid !== "all" ? Number(selectedWid) : websites[0]?.id || 0)
    setLabel(`Server ${items.length + 1}`)
    setUpstreamUrl("")
    setCookie("")
    setProxy("")
    setAutomationJobId("0")
    setPoolSourceId("0")
    setStatus("healthy")
    setOpen(true)
  }

  const openEdit = (row: RecloudPoolSlot) => {
    setEditId(row.id)
    setWid(row.website_id)
    setLabel(row.label)
    setUpstreamUrl(row.upstream_url)
    setCookie("")
    setProxy(row.proxy || "")
    setAutomationJobId(String(row.automation_job_id || 0))
    setPoolSourceId(String(row.pool_source_id || 0))
    setStatus(row.status || "healthy")
    setOpen(true)
  }

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!wid || !upstreamUrl.trim()) return
    setSaving(true)
    try {
      await saveRecloudPoolSlot({
        id: editId,
        website_id: wid,
        label: label.trim() || upstreamUrl.trim(),
        upstream_url: upstreamUrl.trim(),
        cookie: cookie.trim() || undefined,
        proxy: proxy.trim(),
        automation_job_id: Number(automationJobId) || 0,
        pool_source_id: Number(poolSourceId) || 0,
        status,
      })
      setOpen(false)
      toast.success(editId ? "Server updated" : "Server added")
      await load()
    } catch (e: unknown) {
      toast.error(e instanceof Error ? e.message : "Save failed")
    } finally {
      setSaving(false)
    }
  }

  const confirmDelete = async () => {
    if (!deleteTarget) return
    setDeleting(true)
    try {
      await deleteRecloudPoolSlot(deleteTarget.id)
      toast.success(`${deleteTarget.label} deleted`)
      setDeleteTarget(null)
      await load()
    } catch (e: unknown) {
      toast.error(e instanceof Error ? e.message : "Delete failed")
    } finally {
      setDeleting(false)
    }
  }

  const markHealthy = async (row: RecloudPoolSlot) => {
    try {
      await saveRecloudPoolSlot({
        id: row.id,
        website_id: row.website_id,
        label: row.label,
        upstream_url: row.upstream_url,
        proxy: row.proxy,
        automation_job_id: row.automation_job_id,
        pool_source_id: row.pool_source_id || 0,
        status: "healthy",
      })
      toast.success(`${row.label} marked healthy`)
      await load()
    } catch (e: unknown) {
      toast.error(e instanceof Error ? e.message : "Update failed")
    }
  }

  const handleCheckSlot = async (row: RecloudPoolSlot) => {
    setCheckingId(row.id)
    try {
      const res = await checkRecloudPoolSlots({ slot_id: row.id })
      if (res.status === "healthy") {
        toast.success(`${row.label} is working — marked healthy`)
      } else {
        toast.warning(`${row.label}: ${res.last_error || res.status}`)
      }
      await load()
    } catch (e: unknown) {
      toast.error(e instanceof Error ? e.message : "Health check failed")
    } finally {
      setCheckingId(null)
    }
  }

  const handleCheckAll = async () => {
    setCheckingAll(true)
    try {
      const widNum = selectedWid !== "all" ? Number(selectedWid) : undefined
      const res = await checkRecloudPoolSlots({ website_id: widNum })
      toast.success(`Checked ${res.checked ?? 0} servers — ${res.healthy ?? 0} healthy`)
      await load()
    } catch (e: unknown) {
      toast.error(e instanceof Error ? e.message : "Check all failed")
    } finally {
      setCheckingAll(false)
    }
  }

  const handleRunSlotAuto = async (row: RecloudPoolSlot) => {
    setRunningAutoId(row.id)
    try {
      const res = await runRecloudPoolSlotAutomation(row.id)
      toast.success(`Automation started for ${res.label || row.label} (job #${res.job_id})`)
      await load()
    } catch (e: unknown) {
      toast.error(e instanceof Error ? e.message : "Run automation failed")
    } finally {
      setRunningAutoId(null)
    }
  }

  const handleRunAllAuto = async () => {
    setRunningAllAuto(true)
    try {
      const widNum = selectedWid !== "all" ? Number(selectedWid) : undefined
      const res = await runRecloudPoolAllAutomation({
        website_id: widNum,
        missing_only: false,
      })
      toast.success(`Started ${res.started ?? 0} automation job(s)`)
      await load()
    } catch (e: unknown) {
      toast.error(e instanceof Error ? e.message : "Run all automation failed")
    } finally {
      setRunningAllAuto(false)
    }
  }

  const healthyItems = items.filter((r) => r.status === "healthy" && r.has_cookie)
  const otherItems = items.filter((r) => !(r.status === "healthy" && r.has_cookie))
  const visibleItems = activeTab === "healthy" ? healthyItems : otherItems
  const hasAnyAutomation = items.some((r) => slotHasAutomation(r))

  return (
    <div className="space-y-4">
      <PageHeader
        title="Unified Recloud Pool"
        description="One link, multiple recloud upstream servers with instant failover and on-demand automation."
        action={
          <div className="flex flex-wrap items-center gap-2">
            <div className="w-52">
              <ChoiceSelect
                value={selectedWid}
                onValueChange={setSelectedWid}
                items={[
                  { value: "all", label: "All Pool Websites" },
                  ...websites.map((w) => ({ value: String(w.id), label: `${w.name} (${w.domain})` })),
                ]}
                placeholder="All Pool Websites"
              />
            </div>
            <Button variant="outline" size="sm" onClick={handleCheckAll} disabled={checkingAll}>
              <Activity className={`h-4 w-4 mr-1.5 ${checkingAll ? "animate-pulse" : ""}`} />
              {checkingAll ? "Checking..." : "Check All"}
            </Button>
            {hasAnyAutomation && (
              <Button
                variant="outline"
                size="sm"
                onClick={handleRunAllAuto}
                disabled={runningAllAuto}
                title="Manually trigger all linked automation jobs (use when every cookie is missing)"
              >
                <Play className={`h-4 w-4 mr-1.5 ${runningAllAuto ? "animate-pulse" : ""}`} />
                {runningAllAuto ? "Starting..." : "Run All Auto"}
              </Button>
            )}
            <Button variant="outline" size="sm" onClick={load} disabled={loading}>
              <RefreshCw className={`h-4 w-4 mr-1.5 ${loading ? "animate-spin" : ""}`} />
              Refresh
            </Button>
            <Button size="sm" onClick={openAdd}>
              <PlusIcon className="h-4 w-4 mr-1.5" />
              Add Server
            </Button>
          </div>
        }
      />

      <div className="inline-flex items-center rounded-lg border bg-muted/40 p-1 gap-1">
        <button
          type="button"
          onClick={() => setActiveTab("healthy")}
          className={`inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-sm font-medium transition-colors ${
            activeTab === "healthy"
              ? "bg-background text-foreground shadow-xs"
              : "text-muted-foreground hover:text-foreground"
          }`}
        >
          Healthy
          <span className="inline-flex items-center justify-center rounded-full bg-emerald-500/15 text-emerald-700 px-1.5 py-0.2 text-xs font-semibold">
            {healthyItems.length}
          </span>
        </button>
        <button
          type="button"
          onClick={() => setActiveTab("other")}
          className={`inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-sm font-medium transition-colors ${
            activeTab === "other"
              ? "bg-background text-foreground shadow-xs"
              : "text-muted-foreground hover:text-foreground"
          }`}
        >
          Down / Cooldown / Missing
          <span className="inline-flex items-center justify-center rounded-full bg-amber-500/15 text-amber-700 px-1.5 py-0.2 text-xs font-semibold">
            {otherItems.length}
          </span>
        </button>
      </div>

      <Card>
        <CardContent className="p-0">
          <div className="overflow-x-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="whitespace-nowrap">Label</TableHead>
                  <TableHead className="whitespace-nowrap">Upstream URL</TableHead>
                  <TableHead className="whitespace-nowrap">Cookie</TableHead>
                  <TableHead className="whitespace-nowrap">Status</TableHead>
                  <TableHead className="whitespace-nowrap">Issue</TableHead>
                  <TableHead className="text-right whitespace-nowrap">Actions</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {loading ? (
                  <TableRow>
                    <TableCell colSpan={6} className="py-10 text-center text-muted-foreground">
                      Loading servers...
                    </TableCell>
                  </TableRow>
                ) : visibleItems.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={6} className="py-10 text-center text-muted-foreground">
                      {activeTab === "healthy" ? "No healthy servers with cookies." : "All servers are healthy."}
                    </TableCell>
                  </TableRow>
                ) : (
                  visibleItems.map((row) => {
                    const info = formatIssueBadge(row)
                    return (
                      <TableRow key={row.id}>
                        <TableCell className="font-medium whitespace-nowrap">
                          <div className="flex items-center gap-1.5">
                            <span>{row.label}</span>
                            {row.automation_job_id > 0 && (
                              <span
                                title={`Linked to Automation Job #${row.automation_job_id}`}
                                className="inline-flex items-center px-1.5 py-0.5 rounded bg-violet-500/10 text-violet-700 border border-violet-500/25 text-[10px] font-semibold"
                              >
                                Auto
                              </span>
                            )}
                            {row.pool_source_id && row.pool_source_id > 0 ? (
                              <span
                                title={`Shares cookie from ${row.pool_source_label || `Server #${row.pool_source_id}`}`}
                                className="inline-flex items-center px-1.5 py-0.5 rounded bg-sky-500/10 text-sky-700 border border-sky-500/25 text-[10px] font-medium"
                              >
                                Pool: {row.pool_source_label || `#${row.pool_source_id}`}
                              </span>
                            ) : null}
                            {row.pooled_count && row.pooled_count > 0 ? (
                              <span
                                title={`${row.pooled_count} server(s) share cookie from this server`}
                                className="inline-flex items-center px-1.5 py-0.5 rounded bg-indigo-500/10 text-indigo-700 border border-indigo-500/25 text-[10px] font-medium"
                              >
                                Source ({row.pooled_count})
                              </span>
                            ) : null}
                          </div>
                        </TableCell>
                        <TableCell className="font-mono text-xs text-muted-foreground whitespace-nowrap">
                          {row.upstream_url}
                        </TableCell>
                        <TableCell className="whitespace-nowrap">
                          {row.has_cookie ? (
                            <span className="inline-flex items-center gap-1 text-xs font-medium text-emerald-700 bg-emerald-500/10 border border-emerald-500/25 px-2 py-0.5 rounded-full">
                              <CheckCircle2 className="h-3.5 w-3.5 shrink-0" /> {row.cookie_len}b
                            </span>
                          ) : (
                            <span className="inline-flex items-center gap-1 text-xs font-medium text-amber-700 bg-amber-500/10 border border-amber-500/25 px-2 py-0.5 rounded-full">
                              <AlertTriangle className="h-3.5 w-3.5 shrink-0" /> Missing
                            </span>
                          )}
                        </TableCell>
                        <TableCell className="whitespace-nowrap">
                          <span
                            className={`inline-flex items-center px-2 py-0.5 rounded-full text-xs font-medium ${
                              row.status === "healthy"
                                ? "bg-emerald-500/15 text-emerald-700"
                                : row.status === "cooldown" || row.status === "refreshing"
                                ? "bg-amber-500/15 text-amber-700"
                                : "bg-red-500/15 text-red-700"
                            }`}
                          >
                            {row.status}
                          </span>
                        </TableCell>
                        <TableCell className="whitespace-nowrap">
                          {info ? (
                            <span
                              title={info.detail}
                              className={`inline-flex items-center px-2 py-0.5 rounded border text-xs font-medium cursor-help ${info.color}`}
                            >
                              {info.tag}
                            </span>
                          ) : (
                            <span className="text-xs text-muted-foreground">—</span>
                          )}
                        </TableCell>
                        <TableCell className="text-right whitespace-nowrap">
                          <div className="inline-flex items-center justify-end gap-1.5">
                            {row.has_cookie && (
                              <Button
                                variant="outline"
                                size="sm"
                                className="h-7 px-2 text-xs"
                                onClick={() => handleCheckSlot(row)}
                                disabled={checkingId === row.id}
                              >
                                {checkingId === row.id ? "..." : "Test"}
                              </Button>
                            )}
                            {slotHasAutomation(row) && (
                              <Button
                                variant="outline"
                                size="sm"
                                className="h-7 px-2 text-xs text-violet-700 border-violet-500/30 hover:bg-violet-500/10"
                                onClick={() => handleRunSlotAuto(row)}
                                disabled={runningAutoId === row.id || runningAllAuto}
                                title="Manually trigger linked automation login"
                              >
                                <Play className="h-3 w-3 mr-1" />
                                {runningAutoId === row.id ? "..." : "Run Auto"}
                              </Button>
                            )}
                            {row.status !== "healthy" && (
                              <Button
                                variant="outline"
                                size="sm"
                                className="h-7 px-2 text-xs text-emerald-700 border-emerald-500/30 hover:bg-emerald-500/10"
                                onClick={() => markHealthy(row)}
                              >
                                Healthy
                              </Button>
                            )}
                            <Button
                              variant="outline"
                              size="sm"
                              className="h-7 px-2 text-xs"
                              onClick={() => openEdit(row)}
                            >
                              <Pencil className="h-3 w-3 mr-1" /> {row.has_cookie ? "Edit" : "Add"}
                            </Button>
                            <Button
                              variant="outline"
                              size="sm"
                              className="h-7 w-7 p-0 text-destructive border-destructive/30 hover:bg-destructive/10 disabled:opacity-40"
                              onClick={() => setDeleteTarget(row)}
                              disabled={Boolean(row.pooled_count && row.pooled_count > 0)}
                              title={
                                row.pooled_count && row.pooled_count > 0
                                  ? `Cannot delete: ${row.pooled_count} server(s) pooled to this server`
                                  : "Delete server"
                              }
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                            </Button>
                          </div>
                        </TableCell>
                      </TableRow>
                    )
                  })
                )}
              </TableBody>
            </Table>
          </div>
        </CardContent>
      </Card>

      <FormOverlay
        open={open}
        onOpenChange={setOpen}
        title={editId ? "Edit Server & Cookie" : "Add Recloud Server"}
        description={
          isMaster
            ? "Configure upstream URL, cookie, optional proxy, and on-demand automation link."
            : "Update upstream URL, cookie, optional proxy, and status."
        }
      >
        <form onSubmit={handleSave} className="space-y-4">
          <Field>
            <FieldLabel>Server Label</FieldLabel>
            <Input
              value={label}
              onChange={(e) => setLabel(e.target.value)}
              placeholder="Server 1"
              required
            />
          </Field>

          <Field>
            <FieldLabel>Upstream URL</FieldLabel>
            <Input
              value={upstreamUrl}
              onChange={(e) => setUpstreamUrl(e.target.value)}
              className="font-mono text-xs"
              placeholder="https://sem1.5starseotools.com"
              required
            />
          </Field>

          <Field>
            <div className="flex items-center justify-between gap-2">
              <FieldLabel>
                Cookie {editId ? "(leave blank to keep existing)" : "(JSON array, GoAuto JSON, or raw header)"}
              </FieldLabel>
              {isMaster && editId && (
                <div className="flex items-center gap-1.5">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    className="h-6 px-2 text-[11px]"
                    disabled={fetchingCookie}
                    onClick={async () => {
                      setFetchingCookie(true)
                      try {
                        const res = await fetchRecloudPoolSlotCookie(editId)
                        setCookie(res.cookie || "")
                        toast.success(res.cookie ? "Fetched saved cookie" : "No cookie saved yet")
                      } catch (e: unknown) {
                        toast.error(e instanceof Error ? e.message : "Failed to fetch cookie")
                      } finally {
                        setFetchingCookie(false)
                      }
                    }}
                  >
                    <Download className="h-3 w-3 mr-1" />
                    {fetchingCookie ? "Fetching..." : "Fetch Saved"}
                  </Button>
                  {cookie && (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="h-6 px-2 text-[11px]"
                      onClick={() => {
                        navigator.clipboard.writeText(cookie)
                        toast.success("Copied cookie")
                      }}
                    >
                      <Copy className="h-3 w-3 mr-1" />
                      Copy
                    </Button>
                  )}
                </div>
              )}
            </div>
            <Textarea
              value={cookie}
              onChange={(e) => {
                setCookie(e.target.value)
                if (e.target.value.trim()) setStatus("healthy")
              }}
              rows={5}
              className="font-mono text-xs"
              placeholder="Paste cookie JSON or name=value; ... string here"
            />
          </Field>

          <div className="grid grid-cols-2 gap-3">
            <Field>
              <FieldLabel>Proxy (optional)</FieldLabel>
              <Input
                value={proxy}
                onChange={(e) => setProxy(e.target.value)}
                className="font-mono text-xs"
                placeholder="host:port:user:pass"
              />
            </Field>
            <Field>
              <FieldLabel>Status</FieldLabel>
              <ChoiceSelect
                value={status}
                onValueChange={setStatus}
                items={[
                  { value: "healthy", label: "healthy" },
                  { value: "cooldown", label: "cooldown" },
                  { value: "refreshing", label: "refreshing" },
                  { value: "down", label: "down" },
                ]}
              />
            </Field>
          </div>

          {isMaster && (
            <>
              <Field>
                <FieldLabel>Share Cookie From Server (Pool)</FieldLabel>
                <ChoiceSelect
                  value={poolSourceId}
                  onValueChange={setPoolSourceId}
                  items={[
                    { value: "0", label: "None (Own Cookie)" },
                    ...items
                      .filter((s) => s.id !== editId && s.website_id === wid && !(s.pool_source_id && s.pool_source_id > 0))
                      .map((s) => ({
                        value: String(s.id),
                        label: `${s.label} (${s.upstream_url.replace(/^https?:\/\//, "")})`,
                      })),
                  ]}
                />
              </Field>

              <Field>
                <FieldLabel>Linked Automation Job (On-Demand)</FieldLabel>
                <ChoiceSelect
                  value={automationJobId}
                  onValueChange={setAutomationJobId}
                  items={[
                    { value: "0", label: "None (Manual Cookie)" },
                    ...autoJobs.map((j) => ({
                      value: String(j.id),
                      label: `#${j.id} — ${j.name} (${j.provider}, ${j.interval_minutes === 0 ? "On-Demand" : `${j.interval_minutes}m`})`,
                    })),
                  ]}
                />
              </Field>
            </>
          )}

          <div className="flex justify-end gap-2 pt-2">
            <Button type="button" variant="outline" onClick={() => setOpen(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={saving}>
              {saving ? "Saving..." : "Save Server"}
            </Button>
          </div>
        </form>
      </FormOverlay>

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(v) => {
          if (!v) setDeleteTarget(null)
        }}
        title={`Delete ${deleteTarget?.label ?? "server"}?`}
        description="This removes the server slot and its saved cookie from the Unified Recloud Pool."
        confirmLabel="Delete"
        pending={deleting}
        onConfirm={confirmDelete}
      />
    </div>
  )
}
