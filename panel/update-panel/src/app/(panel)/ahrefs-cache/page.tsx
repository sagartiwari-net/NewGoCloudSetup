"use client"

import { useState } from "react"
import { Bar, BarChart, CartesianGrid, XAxis, YAxis } from "recharts"

import { ChoiceSelect } from "@/components/choice-select"
import { PageHeader } from "@/components/page-header"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from "@/components/ui/chart"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { Spinner } from "@/components/ui/spinner"
import { useResource } from "@/hooks/use-resource"
import { getAhrefsCacheLogUsers, getAhrefsCacheLogs, getAhrefsCacheStats, listAllWebsites } from "@/lib/api/client"
import type { AhrefsCacheLogRow } from "@/lib/api/client"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { formatTime } from "@/lib/format"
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

function LogsPanel({ websiteId, fixedUser, startDays }: { websiteId: number; fixedUser: string; startDays: string }) {
  const [days, setDays] = useState(startDays)
  const [source, setSource] = useState("all")
  const user = fixedUser
  const [q, setQ] = useState("")
  const [applied, setApplied] = useState({ user: fixedUser, q: "" })
  const [offset, setOffset] = useState(0)
  const limit = 50
  const { data, loading } = useResource(`ahrefs-cache-logs-${websiteId}-${days}-${source}-${applied.user}-${applied.q}-${offset}`, () =>
    getAhrefsCacheLogs({ websiteId, days: Number(days), username: applied.user, source: source === "all" ? "" : source, q: applied.q, limit, offset }),
  )
  const total = data?.total ?? 0
  return (
    <div className="flex flex-col gap-4">
        <form
          className="flex flex-wrap items-center gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            setOffset(0)
            setApplied({ user, q: q.trim() })
          }}
        >
          <Input className="w-56" placeholder="Domain, keyword or report" value={q} onChange={(e) => setQ(e.target.value)} />
          <ChoiceSelect
            value={source}
            onValueChange={(v) => { setSource(v); setOffset(0) }}
            items={[
              { value: "all", label: "All sources" },
              { value: "cache", label: "From cache / Bar storage" },
              { value: "official", label: "From official Ahrefs" },
              { value: "mixed", label: "Part cache, part official" },
            ]}
          />
          <ChoiceSelect
            value={days}
            onValueChange={(v) => { setDays(v); setOffset(0) }}
            items={[
              { value: "1", label: "Today" },
              { value: "7", label: "Last 7 days" },
              { value: "30", label: "Last 30 days" },
            ]}
          />
          <Button type="submit" variant="outline">Search</Button>
        </form>
        {loading && !data ? (
          <div className="flex justify-center py-10"><Spinner /></div>
        ) : (data?.rows ?? []).length === 0 ? (
          <p className="text-sm text-muted-foreground">No requests found.</p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead>
                <tr className="text-left text-muted-foreground">
                  <th className="py-1 pr-3 font-normal">Time</th>
                  <th className="py-1 pr-3 font-normal">User</th>
                  <th className="py-1 pr-3 font-normal">Looked up</th>
                  <th className="py-1 pr-3 font-normal">Report</th>
                  <th className="py-1 pr-3 font-normal">Type</th>
                  <th className="py-1 font-normal">Answered by</th>
                </tr>
              </thead>
              <tbody>
                {(data?.rows ?? []).map((row, i) => {
                  const src = sourceLabel(row)
                  return (
                    <tr key={`${row.ts}-${i}`} className="border-t">
                      <td className="whitespace-nowrap py-1 pr-3 tabular-nums">{formatTime(row.ts)}</td>
                      <td className="py-1 pr-3">{row.username}</td>
                      <td className="max-w-[280px] truncate py-1 pr-3" title={row.target}>{row.target || "—"}</td>
                      <td className="py-1 pr-3">{row.endpoint}{row.status >= 400 ? ` (error ${row.status})` : ""}</td>
                      <td className="py-1 pr-3 capitalize">{row.class || "—"}</td>
                      <td className={`whitespace-nowrap py-1 ${src.tone}`}>{src.text}</td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
        <div className="flex items-center justify-between text-sm text-muted-foreground">
          <span>{total === 0 ? "0" : `${offset + 1}–${Math.min(offset + limit, total)}`} of {n(total)}</span>
          <div className="flex gap-2">
            <Button variant="outline" size="sm" disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - limit))}>Previous</Button>
            <Button variant="outline" size="sm" disabled={offset + limit >= total} onClick={() => setOffset(offset + limit)}>Next</Button>
          </div>
        </div>
    </div>
  )
}

function LogUsers({ websiteId }: { websiteId: number }) {
  const [days, setDays] = useState("7")
  const [find, setFind] = useState("")
  const [applied, setApplied] = useState("")
  const [open, setOpen] = useState<string | null>(null)
  const { data, loading } = useResource(`ahrefs-cache-logusers-${websiteId}-${days}-${applied}`, () =>
    getAhrefsCacheLogUsers({ websiteId, days: Number(days), username: applied }),
  )
  const users = data?.users ?? []
  return (
    <Card>
      <CardHeader>
        <CardTitle>Request logs</CardTitle>
        <CardDescription>Pick a user to see every report they requested: what they looked up and whether the answer came from the cache, Bar storage or the official Ahrefs site.</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <form className="flex flex-wrap items-center gap-2" onSubmit={(e) => { e.preventDefault(); setApplied(find.trim()) }}>
          <Input className="w-48" placeholder="Search username" value={find} onChange={(e) => setFind(e.target.value)} />
          <ChoiceSelect
            value={days}
            onValueChange={setDays}
            items={[
              { value: "1", label: "Today" },
              { value: "7", label: "Last 7 days" },
              { value: "30", label: "Last 30 days" },
            ]}
          />
          <Button type="submit" variant="outline">Search</Button>
        </form>
        {loading && !data ? (
          <div className="flex justify-center py-10"><Spinner /></div>
        ) : users.length === 0 ? (
          <p className="text-sm text-muted-foreground">No requests found.</p>
        ) : (
          <table className="w-full text-sm">
            <thead>
              <tr className="text-left text-muted-foreground">
                <th className="py-1 pr-3 font-normal">User</th>
                <th className="py-1 pr-3 text-right font-normal">Requests</th>
                <th className="py-1 pr-3 text-right font-normal">Cache</th>
                <th className="py-1 pr-3 text-right font-normal">Official</th>
                <th className="py-1 pr-3 font-normal">Last request</th>
                <th className="py-1 text-right font-normal"></th>
              </tr>
            </thead>
            <tbody>
              {users.map((u) => (
                <tr key={u.username} className="cursor-pointer border-t hover:bg-muted/50" onClick={() => setOpen(u.username)}>
                  <td className="py-2 pr-3 font-medium">{u.username || "(unknown)"}</td>
                  <td className="py-2 pr-3 text-right tabular-nums">{n(u.total)}</td>
                  <td className="py-2 pr-3 text-right tabular-nums">{n(u.cache + u.mixed)}</td>
                  <td className="py-2 pr-3 text-right tabular-nums">{n(u.official + u.mixed)}</td>
                  <td className="whitespace-nowrap py-2 pr-3 tabular-nums">{formatTime(u.last)}</td>
                  <td className="py-2 text-right"><Button variant="outline" size="sm" type="button">View logs</Button></td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </CardContent>
      <Dialog open={open !== null} onOpenChange={(next) => { if (!next) setOpen(null) }}>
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

export default function AhrefsCachePage() {
  const [days, setDays] = useState("30")
  const [websiteId, setWebsiteId] = useState("0")
  const { data: websites } = useResource("ahrefs-cache-websites", () => listAllWebsites())
  const { data, loading } = useResource(`ahrefs-cache-${days}-${websiteId}`, () =>
    getAhrefsCacheStats({ websiteId: Number(websiteId), days: Number(days) }),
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
            <RankTable title="By user" description="Busiest users and how much of their use the cache absorbed." rows={data?.by_user ?? []} />
          </TabsContent>
          <TabsContent value="logs" className="flex flex-col gap-6">
            <LogUsers websiteId={Number(websiteId)} />
          </TabsContent>
          <TabsContent value="storage" className="flex flex-col gap-6">
          <Card>
            <CardHeader>
              <CardTitle>What the cache holds right now</CardTitle>
              <CardDescription>
                {now ? "Live from the proxy. Hits and misses count since the proxy last restarted; the daily numbers below keep the full history." : "The proxy did not answer, so the live cache numbers are not available."}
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
