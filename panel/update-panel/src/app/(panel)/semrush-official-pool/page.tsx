"use client"

import { useCallback, useEffect, useMemo, useState } from "react"
import Link from "next/link"
import { toast } from "sonner"
import {
  CheckCircle2Icon,
  CopyIcon,
  EyeIcon,
  RefreshCwIcon,
  ServerIcon,
  Trash2Icon,
  XCircleIcon,
} from "lucide-react"
import { PageHeader } from "@/components/page-header"
import { Card } from "@/components/ui/card"
import { Button } from "@/components/ui/button"
import { Textarea } from "@/components/ui/textarea"
import { ChoiceSelect } from "@/components/choice-select"
import { ConfirmDialog } from "@/components/confirm-dialog"
import { FormOverlay } from "@/components/form-overlay"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table"
import {
  deleteSemrushOfficialSlot,
  fetchSemrushOfficialSlotCookie,
  listSemrushOfficialPool,
  saveSemrushOfficialConfig,
  syncRankyToolsOfficialPool,
  toggleSemrushOfficialShowLimit,
  type SemrushOfficialSlot,
} from "@/lib/api/client"

export default function SemrushOfficialPoolPage() {
  const [items, setItems] = useState<SemrushOfficialSlot[]>([])
  const [websites, setWebsites] = useState<{ id: number; name: string; domain: string }[]>([])
  const [logs, setLogs] = useState<{ time: string; website_id: number; level: string; message: string }[]>([])
  const [websiteFilter, setWebsiteFilter] = useState<string>("all")
  const [autoLoginSlots, setAutoLoginSlots] = useState<string>("1")
  const [savingConfig, setSavingConfig] = useState(false)
  const [tab, setTab] = useState<"healthy" | "issues">("healthy")
  const [loading, setLoading] = useState(true)
  const [syncingRanky, setSyncingRanky] = useState(false)

  const [deleteTarget, setDeleteTarget] = useState<SemrushOfficialSlot | null>(null)
  const [deleting, setDeleting] = useState(false)

  const [cookieViewOpen, setCookieViewOpen] = useState(false)
  const [cookieViewLabel, setCookieViewLabel] = useState("")
  const [cookieViewValue, setCookieViewValue] = useState("")
  const [cookieViewLoading, setCookieViewLoading] = useState(false)

  function formatCookieAsJSON(raw: string): string {
    const trimmed = raw.trim()
    if (!trimmed) return ""
    if (trimmed.startsWith("[")) {
      try {
        return JSON.stringify(JSON.parse(trimmed), null, 2)
      } catch {
        return trimmed
      }
    }
    const items = trimmed
      .split(";")
      .map((part) => part.trim())
      .filter(Boolean)
      .map((part) => {
        const eq = part.indexOf("=")
        if (eq <= 0) return null
        return {
          domain: ".semrush.com",
          path: "/",
          name: part.slice(0, eq).trim(),
          value: part.slice(eq + 1).trim(),
        }
      })
      .filter(Boolean)
    return items.length > 0 ? JSON.stringify(items, null, 2) : trimmed
  }

  async function handleViewCookie(slot: SemrushOfficialSlot) {
    setCookieViewLabel(slot.label || `Slot #${slot.id}`)
    setCookieViewValue("")
    setCookieViewOpen(true)
    setCookieViewLoading(true)
    try {
      const res = await fetchSemrushOfficialSlotCookie(slot.id)
      setCookieViewValue(formatCookieAsJSON(res.cookie || ""))
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "Failed to fetch saved cookie")
      setCookieViewOpen(false)
    } finally {
      setCookieViewLoading(false)
    }
  }

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const res = await listSemrushOfficialPool(websiteFilter)
      setItems(res.items || [])
      setWebsites(res.websites || [])
      setLogs(res.logs || [])
      if (typeof res.auto_login_slots === "number") {
        setAutoLoginSlots(String(res.auto_login_slots))
      }
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "Failed to load Semrush Official Pool")
    } finally {
      setLoading(false)
    }
  }, [websiteFilter])

  useEffect(() => {
    void load()
  }, [load])

  const selectedWebsiteId = useMemo(() => {
    if (websiteFilter !== "all") return Number(websiteFilter) || 0
    return websites[0]?.id || 0
  }, [websiteFilter, websites])

  const healthyItems = useMemo(
    () => items.filter((s) => s.status === "healthy" && s.has_cookie),
    [items],
  )
  const issueItems = useMemo(
    () => items.filter((s) => !(s.status === "healthy" && s.has_cookie)),
    [items],
  )
  const visibleItems = tab === "healthy" ? healthyItems : issueItems

  async function handleAutoLoginSlotChange(val: string) {
    setAutoLoginSlots(val)
    if (!selectedWebsiteId) {
      toast.error("Select a Semrush website first")
      return
    }
    setSavingConfig(true)
    try {
      await saveSemrushOfficialConfig(selectedWebsiteId, Number(val))
      toast.success(`Active Auto-Login servers set to ${val}`)
      await load()
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "Failed to save config")
    } finally {
      setSavingConfig(false)
    }
  }

  async function handleSyncRanky() {
    if (!selectedWebsiteId) {
      toast.error("Select a Semrush website first")
      return
    }
    setSyncingRanky(true)
    toast.info("Scanning live RankyTools load balancers…")
    try {
      const res = await syncRankyToolsOfficialPool(selectedWebsiteId, true)
      toast.success(
        `RankyTools sync done: +${res.added || 0} added, ${res.updated || 0} updated, -${res.removed || 0} removed`,
      )
      await load()
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "RankyTools sync failed")
    } finally {
      setSyncingRanky(false)
    }
  }

  async function handleDelete() {
    if (!deleteTarget) return
    setDeleting(true)
    try {
      await deleteSemrushOfficialSlot(deleteTarget.id)
      toast.success("Slot removed")
      setDeleteTarget(null)
      await load()
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "Failed to delete slot")
    } finally {
      setDeleting(false)
    }
  }

  function renderSourceBadge(src: SemrushOfficialSlot["source_type"]) {
    if (src === "account_pool") {
      return (
        <span className="inline-flex items-center rounded-md bg-blue-500/10 px-2 py-0.5 text-xs font-medium text-blue-600 dark:text-blue-400">
          Auto-Login (Email)
        </span>
      )
    }
    if (src === "mapped_account") {
      return (
        <span className="inline-flex items-center rounded-md bg-emerald-500/10 px-2 py-0.5 text-xs font-medium text-emerald-600 dark:text-emerald-400">
          Mapped Account (JSON)
        </span>
      )
    }
    if (src === "rankytools") {
      return (
        <span className="inline-flex items-center rounded-md bg-purple-500/10 px-2 py-0.5 text-xs font-medium text-purple-600 dark:text-purple-400">
          RankyTools Dynamic
        </span>
      )
    }
    return (
      <span className="inline-flex items-center rounded-md bg-zinc-500/10 px-2 py-0.5 text-xs font-medium text-zinc-600 dark:text-zinc-400">
        Manual
      </span>
    )
  }

  return (
    <div className="space-y-6">
      <PageHeader
        title="Semrush Official Pool"
        description="Master overview of all live www.semrush.com servers. Manual cookies & proxies are managed directly in Mapped Accounts; email auto-login accounts are managed in Pool Accounts."
        action={
          <Button onClick={handleSyncRanky} disabled={syncingRanky}>
            <RefreshCwIcon className={`mr-1.5 size-4 ${syncingRanky ? "animate-spin" : ""}`} />
            {syncingRanky ? "Syncing RankyTools…" : "Sync RankyTools"}
          </Button>
        }
      />

      <Card className="p-4">
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div className="flex items-center gap-2">
            <Button
              size="sm"
              variant={tab === "healthy" ? "default" : "outline"}
              onClick={() => setTab("healthy")}
            >
              <CheckCircle2Icon className="mr-1.5 size-3.5" />
              Healthy ({healthyItems.length})
            </Button>
            <Button
              size="sm"
              variant={tab === "issues" ? "default" : "outline"}
              onClick={() => setTab("issues")}
            >
              <XCircleIcon className="mr-1.5 size-3.5" />
              Down / Missing ({issueItems.length})
            </Button>
          </div>

          <div className="flex flex-wrap items-center gap-3">
            <div className="w-56">
              <ChoiceSelect
                value={websiteFilter}
                onValueChange={setWebsiteFilter}
                items={[
                  { value: "all", label: "All Semrush Websites" },
                  ...websites.map((w) => ({ value: String(w.id), label: w.name })),
                ]}
              />
            </div>

            <Button variant="outline" size="icon" onClick={() => void load()} title="Refresh">
              <RefreshCwIcon className={`size-4 ${loading ? "animate-spin" : ""}`} />
            </Button>
          </div>
        </div>
      </Card>

      <Card className="overflow-hidden">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Server</TableHead>
              <TableHead>Source</TableHead>
              <TableHead>Website</TableHead>
              <TableHead>Status</TableHead>
              <TableHead>Cookie / Proxy</TableHead>
              <TableHead className="text-right">Manage</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {loading ? (
              <TableRow>
                <TableCell colSpan={6} className="py-10 text-center text-sm text-muted-foreground">
                  Loading pool servers…
                </TableCell>
              </TableRow>
            ) : visibleItems.length === 0 ? (
              <TableRow>
                <TableCell colSpan={6} className="py-10 text-center text-sm text-muted-foreground">
                  No servers in this tab.
                </TableCell>
              </TableRow>
            ) : (
              visibleItems.map((slot, idx) => (
                <TableRow key={`${slot.source_type}-${slot.id}`}>
                  <TableCell className="font-medium">
                    <div className="flex items-center gap-2">
                      <ServerIcon className="size-4 text-muted-foreground" />
                      <div>
                        <div>Server {idx + 1}</div>
                        <div className="text-xs text-muted-foreground">{slot.label}</div>
                      </div>
                    </div>
                  </TableCell>
                  <TableCell>
                    {renderSourceBadge(slot.source_type)}
                    {slot.semrush_uid && (
                      <div className="mt-1 text-[11px] text-muted-foreground">UID: {slot.semrush_uid}</div>
                    )}
                  </TableCell>
                  <TableCell>
                    <div className="text-sm">{slot.website_name || `#${slot.website_id}`}</div>
                    <div className="text-xs text-muted-foreground">{slot.website_domain}</div>
                  </TableCell>
                  <TableCell>
                    {slot.status === "healthy" && slot.has_cookie ? (
                      <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/10 px-2.5 py-0.5 text-xs font-medium text-emerald-600 dark:text-emerald-400">
                        <span className="size-1.5 rounded-full bg-emerald-500" />
                        Healthy
                      </span>
                    ) : (
                      <div className="space-y-0.5">
                        <span className="inline-flex items-center gap-1 rounded-full bg-red-500/10 px-2.5 py-0.5 text-xs font-medium text-red-600 dark:text-red-400">
                          <span className="size-1.5 rounded-full bg-red-500" />
                          {slot.status || "Down"}
                        </span>
                        {slot.last_error && (
                          <div className="max-w-[220px] truncate text-[11px] text-muted-foreground" title={slot.last_error}>
                            {slot.last_error}
                          </div>
                        )}
                      </div>
                    )}
                  </TableCell>
                  <TableCell className="text-xs text-muted-foreground">
                    <div>{slot.has_cookie ? `Saved (${slot.cookie_len} chars)` : "No cookie"}</div>
                    {slot.proxy ? <div>Proxy: {slot.proxy}</div> : <div>Direct</div>}
                  </TableCell>
                  <TableCell className="text-right">
                    <div className="flex items-center justify-end gap-1.5">
                      {slot.source_type === "rankytools" && (
                        <Button
                          size="sm"
                          variant={slot.show_limit ? "default" : "outline"}
                          onClick={async () => {
                            try {
                              const next = !slot.show_limit
                              await toggleSemrushOfficialShowLimit(slot.id, next)
                              setItems((prev) =>
                                prev.map((it) => (it.id === slot.id ? { ...it, show_limit: next } : it)),
                              )
                              toast.success(`Limit icon ${next ? "shown" : "hidden"} for ${slot.label}`)
                            } catch (e) {
                              toast.error(e instanceof Error ? e.message : "Failed to update")
                            }
                          }}
                          title="Toggle floating limit icon (rate limits stay enforced)"
                        >
                          Icon: {slot.show_limit ? "On" : "Off"}
                        </Button>
                      )}
                      {slot.has_cookie && (
                        <Button
                          size="icon"
                          variant="ghost"
                          onClick={() => void handleViewCookie(slot)}
                          title="View saved cookie"
                        >
                          <EyeIcon className="size-4" />
                        </Button>
                      )}
                      {slot.source_type === "account_pool" ? (
                        <Link href="/account-pool">
                          <Button size="sm" variant="outline">
                            Pool Accounts
                          </Button>
                        </Link>
                      ) : slot.source_type === "mapped_account" ? (
                        <Link href="/accounts">
                          <Button size="sm" variant="outline">
                            Mapped Accounts
                          </Button>
                        </Link>
                      ) : (
                        <Button
                          size="icon"
                          variant="ghost"
                          className="text-destructive hover:text-destructive"
                          onClick={() => setDeleteTarget(slot)}
                          title="Remove slot"
                        >
                          <Trash2Icon className="size-4" />
                        </Button>
                      )}
                    </div>
                  </TableCell>
                </TableRow>
              ))
            )}
          </TableBody>
        </Table>
      </Card>

      {logs.length > 0 && (
        <Card className="p-4">
          <div className="mb-2 text-sm font-semibold">Recent Sync &amp; Failover Logs</div>
          <div className="max-h-56 space-y-1.5 overflow-y-auto font-mono text-xs">
            {logs.map((entry, idx) => (
              <div
                key={`${entry.time}-${idx}`}
                className={`flex items-start gap-2 rounded px-2 py-1 ${
                  entry.level === "error"
                    ? "bg-red-50 text-red-700"
                    : entry.level === "warn"
                      ? "bg-amber-50 text-amber-800"
                      : "bg-muted/50 text-muted-foreground"
                }`}
              >
                <span className="shrink-0 opacity-75">
                  {new Date(entry.time).toLocaleTimeString()}
                </span>
                <span className="break-all">{entry.message}</span>
              </div>
            ))}
          </div>
        </Card>
      )}

      <FormOverlay
        open={cookieViewOpen}
        onOpenChange={setCookieViewOpen}
        title={`Saved Cookie — ${cookieViewLabel}`}
        description="Formatted as Cookie-Editor JSON (Master-only)."
      >
        <div className="space-y-3 min-w-0">
          <Textarea
            rows={10}
            readOnly
            value={cookieViewLoading ? "Loading saved cookie…" : cookieViewValue}
            className="w-full min-w-0 max-h-72 overflow-y-auto whitespace-pre-wrap break-all font-mono text-xs"
          />
          <div className="flex justify-end gap-2">
            <Button
              variant="outline"
              onClick={async () => {
                try {
                  await navigator.clipboard.writeText(cookieViewValue)
                  toast.success("Copied JSON cookie")
                } catch {
                  toast.error("Copy failed")
                }
              }}
              disabled={!cookieViewValue}
            >
              <CopyIcon className="mr-1.5 size-3.5" />
              Copy JSON
            </Button>
            <Button onClick={() => setCookieViewOpen(false)}>Close</Button>
          </div>
        </div>
      </FormOverlay>

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(o) => !o && setDeleteTarget(null)}
        title="Remove Semrush Server?"
        description={`Remove "${deleteTarget?.label || "this slot"}" from the official Semrush pool?`}
        confirmLabel={deleting ? "Removing…" : "Remove"}
        pending={deleting}
        onConfirm={handleDelete}
      />
    </div>
  )
}
