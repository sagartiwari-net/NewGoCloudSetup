"use client"

import { useState } from "react"
import Link from "next/link"
import { Bar, BarChart, CartesianGrid, XAxis, YAxis } from "recharts"
import { useAuth } from "@/components/auth-provider"
import { ChoiceSelect } from "@/components/choice-select"
import { PageHeader } from "@/components/page-header"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from "@/components/ui/chart"
import { Spinner } from "@/components/ui/spinner"
import { useResource } from "@/hooks/use-resource"
import { getAhrefsBarOverview } from "@/lib/api/client"
import { dayLabel } from "@/lib/format"

const chartConfig = {
  cache: { label: "From server cache", color: "var(--chart-2)" },
  official: { label: "From official Ahrefs", color: "var(--primary)" },
  errors: { label: "Failed", color: "var(--destructive)" },
} satisfies ChartConfig

const links = [
  { href: "/ahrefs-bar/accounts", label: "Accounts", hint: "Ahrefs token pool" },
  { href: "/ahrefs-bar/sessions", label: "Sessions", hint: "Who uses which account + assign" },
  { href: "/ahrefs-bar/portals", label: "Portals", hint: "aMember / tm-check sites" },
  { href: "/ahrefs-bar/defaults", label: "Defaults", hint: "Hourly / daily / TTL" },
  { href: "/ahrefs-bar/users", label: "User limits", hint: "Per-login overrides" },
  { href: "/ahrefs-bar/usage", label: "Usage", hint: "Request log + failover" },
  { href: "/ahrefs-bar/cache", label: "File cache", hint: "Browse / search / delete backup" },
  { href: "/ahrefs-bar/download", label: "Download", hint: "Extension zip" },
]

export default function AhrefsBarOverviewPage() {
  const { session } = useAuth()
  const [days, setDays] = useState("1")
  const { data, loading } = useResource(`${session?.role ?? "none"}-overview-${days}`, () => getAhrefsBarOverview(days))

  const usage = data?.usage
  const totals = usage?.totals
  const fc = data?.file_cache
  const fmtBytes = (n?: number) => {
    const v = Number(n ?? 0)
    if (v < 1024) return `${v} B`
    if (v < 1024 ** 2) return `${(v / 1024).toFixed(1)} KB`
    if (v < 1024 ** 3) return `${(v / 1024 ** 2).toFixed(1)} MB`
    return `${(v / 1024 ** 3).toFixed(2)} GB`
  }
  const fmtCount = (n?: number) => Number(n ?? 0).toLocaleString()
  const stats = [
    { label: "Live sessions", value: data?.live_sessions ?? 0 },
    { label: "Active accounts", value: data?.accounts_active ?? 0 },
    { label: "Bad / cooldown", value: data?.accounts_bad ?? 0 },
    { label: "Portals", value: data?.portals_total ?? 0 },
    { label: "Accounts total", value: data?.accounts_total ?? 0 },
  ]
  const usageCards = [
    { label: "Total requests", value: fmtCount(totals?.total), hint: "Cache + official + failed" },
    {
      label: "Cache share",
      value: usage?.cache_percent == null ? "—" : `${usage.cache_percent.toFixed(1)}%`,
      hint: "Of the data shown, how much came from cache",
    },
    { label: "From server cache", value: fmtCount(totals?.cache), hint: "Calls to Ahrefs saved" },
    { label: "From official Ahrefs", value: fmtCount(totals?.official), hint: "Real calls on the shared accounts" },
    { label: "Credits charged", value: fmtCount(totals?.credits), hint: "Taken from the users' limits" },
    { label: "Failed requests", value: fmtCount(totals?.errors), hint: "Limit reached, blocked, or Ahrefs error" },
  ]
  const series = (usage?.daily ?? []).map((row) => ({ ...row, day: dayLabel(row.day) }))
  const shortHistory = usage?.history_from && usage.history_from > usage.since
  const cacheStats = fc?.enabled
    ? [
        { label: "Cached domains", value: fmtCount(fc.url_entries) },
        { label: "Domain cache size", value: fmtBytes(fc.url_bytes) },
        { label: "Cached keywords", value: fmtCount(fc.kw_entries) },
        { label: "Keyword cache size", value: fmtBytes(fc.kw_bytes) },
      ]
    : []

  return (
    <>
      <PageHeader
        title="Ahrefs Bar"
        description="Manage token pools, portals, credit defaults, and usage for the ToolsMandi Ahrefs toolbar."
        action={
          <div className="w-44">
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
        <>
          <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-5">
            {stats.map((s) => (
              <Card key={s.label}>
                <CardContent className="pt-6">
                  <div className="text-sm text-muted-foreground">{s.label}</div>
                  <div className="mt-1 text-2xl font-semibold tabular-nums">{s.value}</div>
                </CardContent>
              </Card>
            ))}
          </div>
          <p className="mt-6 mb-3 text-sm text-muted-foreground">
            Days follow Indian time (midnight IST).
            {session?.role === "reseller" ? " Showing only your reseller data." : " Master sees all resellers combined."}
            {shortHistory ? ` Numbers are available from ${dayLabel(usage.history_from)}.` : ""}
          </p>
          <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
            {usageCards.map((c) => (
              <Card key={c.label}>
                <CardContent className="pt-6">
                  <div className="text-sm text-muted-foreground">{c.label}</div>
                  <div className="mt-1 text-2xl font-semibold tabular-nums">{c.value}</div>
                  <div className="mt-1 text-xs text-muted-foreground">{c.hint}</div>
                </CardContent>
              </Card>
            ))}
          </div>
          {series.length > 1 && (
            <Card className="mt-6">
              <CardHeader>
                <CardTitle>Requests per day</CardTitle>
                <CardDescription>Where each day&apos;s answers came from.</CardDescription>
              </CardHeader>
              <CardContent>
                <ChartContainer config={chartConfig} className="h-72 w-full">
                  <BarChart data={series}>
                    <CartesianGrid vertical={false} stroke="var(--border)" />
                    <XAxis dataKey="day" tickLine={false} axisLine={false} />
                    <YAxis allowDecimals={false} tickLine={false} axisLine={false} />
                    <ChartTooltip content={<ChartTooltipContent />} />
                    <Bar dataKey="cache" stackId="a" fill="var(--color-cache)" />
                    <Bar dataKey="official" stackId="a" fill="var(--color-official)" />
                    <Bar dataKey="errors" stackId="a" fill="var(--color-errors)" radius={[4, 4, 0, 0]} />
                  </BarChart>
                </ChartContainer>
              </CardContent>
            </Card>
          )}
          {cacheStats.length > 0 && (
            <div className="mt-6">
              <p className="mb-3 text-sm text-muted-foreground">
                Server file cache (shared backup) — counts and size only; listing keys is skipped to keep this page fast.
                {fc?.ttl_hours ? ` TTL ~${fc.ttl_hours}h.` : ""}
                {fc?.url_cap_gb || fc?.kw_cap_gb
                  ? ` Caps: domains ${fc.url_cap_gb ?? "—"}GB / keywords ${fc.kw_cap_gb ?? "—"}GB.`
                  : ""}
              </p>
              <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
                {cacheStats.map((s) => (
                  <Card key={s.label}>
                    <CardContent className="pt-6">
                      <div className="text-sm text-muted-foreground">{s.label}</div>
                      <div className="mt-1 text-2xl font-semibold tabular-nums">{s.value}</div>
                    </CardContent>
                  </Card>
                ))}
              </div>
            </div>
          )}
        </>
      )}
      <div className="mt-8 grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        {links.map((l) => (
          <Link key={l.href} href={l.href} className="rounded-xl border bg-card p-4 transition hover:border-foreground/20">
            <div className="font-medium">{l.label}</div>
            <div className="mt-1 text-sm text-muted-foreground">{l.hint}</div>
          </Link>
        ))}
      </div>
    </>
  )
}
