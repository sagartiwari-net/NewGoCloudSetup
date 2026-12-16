"use client"

import { useState } from "react"
import { Bar, BarChart, CartesianGrid, XAxis, YAxis } from "recharts"

import { useAuth } from "@/components/auth-provider"
import { ChoiceSelect } from "@/components/choice-select"
import { ConfirmDialog } from "@/components/confirm-dialog"
import { DataTable, type DataColumn } from "@/components/data-table"
import { PageHeader } from "@/components/page-header"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from "@/components/ui/chart"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { Spinner } from "@/components/ui/spinner"
import { useResource } from "@/hooks/use-resource"
import { clearAhrefsCacheLogs, getAhrefsCacheLogUsers, getAhrefsCacheLogs, getAhrefsCacheStats, getAhrefsCacheUsers, listAllWebsites } from "@/lib/api/client"
import type { AhrefsCacheLogRow, AhrefsCacheLogUser } from "@/lib/api/client"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { formatTime } from "@/lib/format"
import { runMutation } from "@/lib/mutate"
import { useListPage } from "@/lib/page-size"
import type { AhrefsCacheCounts } from "@/lib/api/client"
import { dayLabel } from "@/lib/format"

const chartConfig = {
  cache: { label: "From cache", color: "var(--chart-2)" },
  mixed: { label: "Part cache / part official", color: "var(--chart-3)" },
  official: { label: "From official Ahrefs", color: "var(--primary)" },
} satisfies ChartConfig

const n = (v: number) => v.toLocaleString()
const pct = (c: AhrefsCacheCounts) => (c.total > 0 ? `${((c.cache * 100) / c.total).toFixed(1)}%` : "—")

function RankTable({ title, description, rows }: { title: string; description: string; rows: Array<AhrefsCacheCounts & { name: string }> }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        <CardDescription>{description}</CardDescription>
      </CardHeader>
      <CardContent>
        {rows.length === 0 ? (
          <p className="text-sm text-muted-foreground">No data yet.</p>
        ) : (
          <table className="w-full text-sm">
            <thead>
              <tr className="text-left text-muted-foreground">
                <th className="py-1 pr-2 font-normal">Name</th>
                <th className="py-1 pr-2 text-right font-normal">Total</th>
                <th className="py-1 pr-2 text-right font-normal">Cache</th>
                <th className="py-1 pr-2 text-right font-normal">Official</th>
                <th className="py-1 text-right font-normal">Cache %</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.name} className="border-t">
                  <td className="max-w-[260px] truncate py-1 pr-2">{r.name || "(none)"}</td>
                  <td className="py-1 pr-2 text-right tabular-nums">{n(r.total)}</td>
                  <td className="py-1 pr-2 text-right tabular-nums">{n(r.cache + r.mixed)}</td>
                  <td className="py-1 pr-2 text-right tabular-nums">{n(r.official + r.mixed)}</td>
                  <td className="py-1 text-right tabular-nums">{pct(r)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </CardContent>
    </Card>
  )
}

// where one answer came from, in plain words (the proxy tags it: HIT / HIT-ROWS / PART / LOCAL-EXPORT / FREE-EXPORT / MISS / FRESH)
function sourceLabel(row: AhrefsCacheLogRow): { text: string; tone: string } {
  switch (row.tag) {
    case "HIT":
      return { text: "Cache", tone: "text-emerald-600" }
    case "FREE-EXPORT":
      return { text: "Cache (free export)", tone: "text-emerald-600" }
    case "HIT-ROWS":
      return { text: "Bar storage (batch rows)", tone: "text-sky-600" }
    case "LOCAL-EXPORT":
      return { text: "Bar storage (export)", tone: "text-sky-600" }
    case "PART":
      return { text: "Part Bar storage, part official", tone: "text-amber-600" }
    case "FRESH":
      return { text: "Official Ahrefs (refresh)", tone: "text-foreground" }
    default:
      return { text: "Official Ahrefs", tone: "text-foreground" }
  }
}

// the request log itself is kept for today and yesterday only; older days live on as totals in Overview
const LOG_DAYS = [
  { value: "1", label: "Today" },
  { value: "yesterday", label: "Yesterday" },
  { value: "2", label: "Today and yesterday" },
]

function ClearLogsButton({ websiteId, username, onDone }: { websiteId: number; username?: string; onDone: () => void }) {
  const { session } = useAuth()
  const [open, setOpen] = useState(false)
  const [pending, setPending] = useState(false)
  if (session?.role !== "master") return null
  return (
    <>
      <Button type="button" variant="destructive" onClick={() => setOpen(true)}>Clear logs</Button>
      <ConfirmDialog
        open={open}
        onOpenChange={setOpen}
        title={username ? `Clear logs of ${username}?` : websiteId ? "Clear logs of this website?" : "Clear logs of all websites?"}
        description="The list of single requests and the Users list are emptied and cannot be brought back. Overview and Reports keep their numbers."
        confirmLabel="Clear logs"
        pending={pending}
        onConfirm={() => {
          setPending(true)
          void runMutation(() => clearAhrefsCacheLogs({ website_id: websiteId, username }), "Logs cleared").then((ok) => {
            setPending(false)
            if (ok) {
              setOpen(false)
              onDone()
            }
          })
        }}
      />
    </>
  )
}

function LogsPanel({ websiteId, fixedUser, startDays }: { websiteId: number; fixedUser: string; startDays: string }) {
  const [days, setDays] = useState(startDays)
  const [source, setSource] = useState("all")
  const [q, setQ] = useState("")
  const [applied, setApplied] = useState("")
  const { page, setPage, pageSize } = useListPage()
  const key = `${websiteId}-${days}-${source}-${fixedUser}-${applied}`
  const { data, loading, reload } = useResource(`ahrefs-cache-logs-${key}-${page}-${pageSize}`, () =>
    getAhrefsCacheLogs({ websiteId, days, username: fixedUser, source: source === "all" ? "" : source, q: applied, page, pageSize }),
  )
  const columns: DataColumn<AhrefsCacheLogRow>[] = [
    { id: "time", header: "Time", cell: (row) => <span className="whitespace-nowrap tabular-nums">{formatTime(row.ts)}</span> },
    { id: "details", header: "Looked up", cell: (row) => <span className="block max-w-[280px] truncate" title={row.target}>{row.target || "—"}</span> },
    { id: "report", header: "Report", cell: (row) => `${row.endpoint}${row.status >= 400 ? ` (error ${row.status})` : ""}` },
    { id: "type", header: "Type", cell: (row) => <span className="capitalize">{row.class || "—"}</span> },
    {
      id: "source",
      header: "Answered by",
      cell: (row) => {
        const src = sourceLabel(row)
        return <span className={`whitespace-nowrap ${src.tone}`}>{src.text}</span>
      },
    },
  ]
  return (
    <div className="flex flex-col gap-4">
      <form
        className="flex flex-wrap items-center gap-2"
        onSubmit={(e) => {
          e.preventDefault()
          setPage(1)
          setApplied(q.trim())
        }}
      >
        <Input className="w-56" placeholder="Domain, keyword or report" value={q} onChange={(e) => setQ(e.target.value)} />
        <div className="w-56">
          <ChoiceSelect
            value={source}
            onValueChange={(v) => { setSource(v); setPage(1) }}
            items={[
              { value: "all", label: "All sources" },
              { value: "cache", label: "From cache / Bar storage" },
              { value: "official", label: "From official Ahrefs" },
              { value: "mixed", label: "Part cache, part official" },
            ]}
          />
        </div>
        <div className="w-52"><ChoiceSelect value={days} onValueChange={(v) => { setDays(v); setPage(1) }} items={LOG_DAYS} /></div>
        <Button type="submit" variant="outline">Search</Button>
        <ClearLogsButton websiteId={websiteId} username={fixedUser} onDone={() => { setPage(1); reload() }} />
      </form>
      <DataTable
        rows={data?.items ?? []}
        columns={columns}
        rowKey={(row) => row.id}
        loading={loading && !data}
        paging={{ page: data?.page ?? page, total: data?.total ?? 0, pageSize, onPageChange: setPage }}
        resetKey={key}
        emptyTitle="No requests"
        emptyDescription="Nothing was requested for this choice."
      />
    </div>
  )
}

function LogUsers({ websiteId }: { websiteId: number }) {
  const [days, setDays] = useState("2")
  const [find, setFind] = useState("")
  const [applied, setApplied] = useState("")
  const [open, setOpen] = useState<string | null>(null)
  const { page, setPage, pageSize } = useListPage()
  const key = `${websiteId}-${days}-${applied}`
  const { data, loading, reload } = useResource(`ahrefs-cache-logusers-${key}-${page}-${pageSize}`, () =>
    getAhrefsCacheLogUsers({ websiteId, days, username: applied, page, pageSize }),
  )
  const columns: DataColumn<AhrefsCacheLogUser>[] = [
    { id: "user", header: "User", cell: (u) => <span className="font-medium">{u.username || "(unknown)"}</span> },
    { id: "requests", header: "Requests", cell: (u) => n(u.total) },
    { id: "cache", header: "Cache", cell: (u) => n(u.cache + u.mixed) },
    { id: "official", header: "Official", cell: (u) => n(u.official + u.mixed) },
    { id: "last", header: "Last request", cell: (u) => <span className="whitespace-nowrap tabular-nums">{formatTime(u.last)}</span> },
    { id: "logs", header: "Logs", cell: (u) => <Button variant="outline" size="sm" type="button" onClick={() => setOpen(u.username)}>View logs</Button> },
  ]
  return (
    <Card>
      <CardHeader>
        <CardTitle>Request logs</CardTitle>
        <CardDescription>Pick a user to see every report they requested and where the answer came from. Single requests are kept for today and yesterday.</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <form className="flex flex-wrap items-center gap-2" onSubmit={(e) => { e.preventDefault(); setPage(1); setApplied(find.trim()) }}>
          <Input className="w-48" placeholder="Search username" value={find} onChange={(e) => setFind(e.target.value)} />
          <div className="w-52"><ChoiceSelect value={days} onValueChange={(v) => { setDays(v); setPage(1) }} items={LOG_DAYS} /></div>
          <Button type="submit" variant="outline">Search</Button>
          <ClearLogsButton websiteId={websiteId} onDone={() => { setPage(1); reload() }} />
        </form>
        <DataTable
          rows={data?.items ?? []}
          columns={columns}
          rowKey={(u) => u.username}
          loading={loading && !data}
          paging={{ page: data?.page ?? page, total: data?.total ?? 0, pageSize, onPageChange: setPage }}
          resetKey={key}
          emptyTitle="No requests"
          emptyDescription="Nobody requested a report in this time."
        />
      </CardContent>
      <Dialog open={open !== null} onOpenChange={(next) => { if (!next) { setOpen(null); reload() } }}>
        <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-5xl">
          <DialogHeader>
            <DialogTitle>Logs for {open}</DialogTitle>
            <DialogDescription>Each line is one report request and where its answer came from.</DialogDescription>
          </DialogHeader>
          {open !== null && <LogsPanel websiteId={websiteId} fixedUser={open} startDays={days} />}
        </DialogContent>
      </Dialog>
    </Card>
  )
}

function UsersPanel({ websiteId, days }: { websiteId: number; days: string }) {
  const [query, setQuery] = useState("")
  const { page, setPage, pageSize } = useListPage()
  const key = `${websiteId}-${days}-${query}`
  const [seen, setSeen] = useState(`${websiteId}-${days}`)
  if (seen !== `${websiteId}-${days}`) {
    setSeen(`${websiteId}-${days}`)
    setPage(1)
  }
  const { data, loading } = useResource(`ahrefs-cache-users-${key}-${page}-${pageSize}`, () =>
    getAhrefsCacheUsers({ websiteId, days, query: query.trim(), page, pageSize }),
  )
  const columns: DataColumn<AhrefsCacheCounts & { name: string }>[] = [
    { id: "name", header: "Name", cell: (r) => <span className="font-medium">{r.name || "(none)"}</span> },
    { id: "total", header: "Total", cell: (r) => n(r.total) },
    { id: "cache", header: "Cache", cell: (r) => n(r.cache + r.mixed) },
    { id: "official", header: "Official", cell: (r) => n(r.official + r.mixed) },
    { id: "share", header: "Cache %", cell: (r) => pct(r) },
  ]
  return (
    <Card>
      <CardHeader>
        <CardTitle>By user</CardTitle>
        <CardDescription>Busiest users first, and how much of their use the cache absorbed.</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <Input className="w-56" placeholder="Search username" value={query} onChange={(e) => { setQuery(e.target.value); setPage(1) }} />
        <DataTable
          rows={data?.items ?? []}
          columns={columns}
          rowKey={(r) => r.name}
          loading={loading && !data}
          paging={{ page: data?.page ?? page, total: data?.total ?? 0, pageSize, onPageChange: setPage }}
          resetKey={key}
          emptyTitle={query ? "No matches" : "No data"}
          emptyDescription="Nobody requested a report in this time."
        />
      </CardContent>
    </Card>
  )
}

export default function AhrefsCachePage() {
  const [days, setDays] = useState("30")
  const [websiteId, setWebsiteId] = useState("0")
  const { data: websites } = useResource("ahrefs-cache-websites", () => listAllWebsites())
  const { data, loading } = useResource(`ahrefs-cache-${days}-${websiteId}`, () =>
    getAhrefsCacheStats({ websiteId: Number(websiteId), days }),
  )
  // only the websites that run on the new cached Ahrefs: named "Ahrefs with cache" or already seen in the cache log
  const withEvents = new Set(data?.event_websites ?? [])
  const ahrefsSites = (websites ?? []).filter((w) => /ahrefs (new|with cache)/i.test(w.name) || withEvents.has(w.id))
  const now = (data?.cache_now ?? null) as Record<string, Record<string, number>> | null
  const classes = ["domain", "keyword"].filter((k) => now && typeof now[k] === "object")
  const mb = (v: number) => (v >= 1024 ? `${(v / 1024).toFixed(2)} GB` : `${v.toFixed(1)} MB`)
  const series = (data?.daily ?? []).map((row) => ({ ...row, day: dayLabel(row.day) }))
  const t = data?.totals
  const officialAll = (t?.official ?? 0) + (t?.mixed ?? 0)
  const cards = [
    { label: "Report requests", value: n(t?.total ?? 0), hint: "Report and data calls that use credits" },
    { label: "Answered by cache", value: n((t?.cache ?? 0) + (t?.mixed ?? 0)), hint: "Never needed a new Ahrefs call (batches count their cached part)" },
    { label: "Sent to official Ahrefs", value: n(officialAll), hint: "Real calls on the shared accounts" },
    { label: "Cache share", value: t && t.total > 0 ? `${((((t.cache + t.mixed * 0.5) * 100) / t.total)).toFixed(1)}%` : "—", hint: "Part-cache batches count as half" },
  ]

  return (
    <>
      <PageHeader
        title="Ahrefs cache"
        description="How many requests came from our cache and how many went to the official Ahrefs site. Use it to see how much load the cache takes off the accounts."
        action={
          <div className="flex gap-2">
            <ChoiceSelect
              value={websiteId}
              onValueChange={setWebsiteId}
              items={[{ value: "0", label: "All Ahrefs websites" }, ...ahrefsSites.map((w) => ({ value: String(w.id), label: w.name }))]}
            />
            <ChoiceSelect
              value={days}
              onValueChange={setDays}
              items={[
                { value: "1", label: "Today" },
                { value: "yesterday", label: "Yesterday" },
                { value: "7", label: "Last 7 days" },
                { value: "30", label: "Last 30 days" },
                { value: "90", label: "Last 90 days" },
              ]}
            />
          </div>
        }
      />
      {loading && !data ? (
        <div className="flex justify-center py-16"><Spinner /></div>
      ) : (
        <Tabs defaultValue="overview" className="flex flex-col gap-6">
          <TabsList>
            <TabsTrigger value="overview">Overview</TabsTrigger>
            <TabsTrigger value="reports">Reports</TabsTrigger>
            <TabsTrigger value="users">Users</TabsTrigger>
            <TabsTrigger value="logs">Logs</TabsTrigger>
            <TabsTrigger value="storage">Storage</TabsTrigger>
          </TabsList>
          <TabsContent value="overview" className="flex flex-col gap-6">
          <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
            {cards.map((c) => (
              <Card key={c.label}>
                <CardContent className="pt-6">
                  <div className="text-sm text-muted-foreground">{c.label}</div>
                  <div className="mt-1 text-2xl font-semibold tabular-nums">{c.value}</div>
                  <div className="mt-1 text-xs text-muted-foreground">{c.hint}</div>
                </CardContent>
              </Card>
            ))}
          </div>
          <Card>
            <CardHeader>
              <CardTitle>Requests per day</CardTitle>
              <CardDescription>Days follow Indian time (midnight IST), like the daily limits.</CardDescription>
            </CardHeader>
            <CardContent>
              <ChartContainer config={chartConfig} className="h-72 w-full">
                <BarChart data={series}>
                  <CartesianGrid vertical={false} stroke="var(--border)" />
                  <XAxis dataKey="day" tickLine={false} axisLine={false} />
                  <YAxis allowDecimals={false} tickLine={false} axisLine={false} />
                  <ChartTooltip content={<ChartTooltipContent />} />
                  <Bar dataKey="cache" stackId="a" fill="var(--color-cache)" />
                  <Bar dataKey="mixed" stackId="a" fill="var(--color-mixed)" />
                  <Bar dataKey="official" stackId="a" fill="var(--color-official)" radius={[4, 4, 0, 0]} />
                </BarChart>
              </ChartContainer>
            </CardContent>
          </Card>
          </TabsContent>
          <TabsContent value="reports" className="flex flex-col gap-6">
            <RankTable title="By cache type" description="Domain reports and keyword reports." rows={data?.by_class ?? []} />
          <RankTable title="By report / endpoint" description="Which Ahrefs calls are the busiest and how well they cache." rows={data?.by_endpoint ?? []} />
          </TabsContent>
          <TabsContent value="users" className="flex flex-col gap-6">
            <UsersPanel websiteId={Number(websiteId)} days={days} />
          </TabsContent>
          <TabsContent value="logs" className="flex flex-col gap-6">
            <LogUsers websiteId={Number(websiteId)} />
          </TabsContent>
          <TabsContent value="storage" className="flex flex-col gap-6">
          <Card>
            <CardHeader>
              <CardTitle>What the cache holds right now</CardTitle>
              <CardDescription>
                {now ? "Live from the proxy. Hits and misses count since the proxy last restarted; the Overview tab keeps 90 days." : "The proxy did not answer, so the live cache numbers are not available."}
              </CardDescription>
            </CardHeader>
            <CardContent>
              {classes.length === 0 ? (
                <p className="text-sm text-muted-foreground">No cache information yet.</p>
              ) : (
                <div className="grid gap-4 sm:grid-cols-2">
                  {classes.map((k) => {
                    const c = now![k]
                    return (
                      <div key={k} className="rounded-lg border p-4">
                        <div className="mb-2 font-medium capitalize">{k === "domain" ? "Domain reports" : "Keyword reports"}</div>
                        <div className="grid grid-cols-2 gap-y-1 text-sm">
                          <span className="text-muted-foreground">Saved pages</span><span className="text-right tabular-nums">{n(c.entries ?? 0)}</span>
                          <span className="text-muted-foreground">Size used</span><span className="text-right tabular-nums">{mb(c.used_mb ?? 0)} of {c.cap_gb} GB</span>
                          <span className="text-muted-foreground">Served from cache</span><span className="text-right tabular-nums">{n(c.hits ?? 0)}</span>
                          <span className="text-muted-foreground">Fetched from Ahrefs</span><span className="text-right tabular-nums">{n(c.misses ?? 0)}</span>
                          <span className="text-muted-foreground">Refreshed by users</span><span className="text-right tabular-nums">{n(c.fresh ?? 0)}</span>
                          <span className="text-muted-foreground">Removed to make room</span><span className="text-right tabular-nums">{n(c.evicted ?? 0)}</span>
                        </div>
                      </div>
                    )
                  })}
                </div>
              )}
            </CardContent>
          </Card>
          </TabsContent>
        </Tabs>
      )}
    </>
  )
}
