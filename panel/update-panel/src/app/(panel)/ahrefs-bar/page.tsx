"use client"

import Link from "next/link"
import { useAuth } from "@/components/auth-provider"
import { PageHeader } from "@/components/page-header"
import { Card, CardContent } from "@/components/ui/card"
import { Spinner } from "@/components/ui/spinner"
import { useResource } from "@/hooks/use-resource"
import { getAhrefsBarOverview } from "@/lib/api/client"

const links = [
  { href: "/ahrefs-bar/accounts", label: "Accounts", hint: "Ahrefs token pool" },
  { href: "/ahrefs-bar/sessions", label: "Sessions", hint: "Who uses which account + assign" },
  { href: "/ahrefs-bar/portals", label: "Portals", hint: "aMember / tm-check sites" },
  { href: "/ahrefs-bar/defaults", label: "Defaults", hint: "Hourly / daily / TTL" },
  { href: "/ahrefs-bar/users", label: "User limits", hint: "Per-login overrides" },
  { href: "/ahrefs-bar/usage", label: "Usage", hint: "Request log + failover" },
  { href: "/ahrefs-bar/download", label: "Download", hint: "Extension zip" },
]

export default function AhrefsBarOverviewPage() {
  const { session } = useAuth()
  const { data, loading } = useResource(`${session?.role ?? "none"}-overview`, () => getAhrefsBarOverview())

  const serverCache = data?.server_cache_24h ?? data?.cache_hits_24h ?? 0
  const official = data?.official_fetches_24h ?? Math.max(0, (data?.requests_24h ?? 0) - serverCache)
  const stats = [
    { label: "Live sessions", value: data?.live_sessions ?? 0 },
    { label: "Active accounts", value: data?.accounts_active ?? 0 },
    { label: "Bad / cooldown", value: data?.accounts_bad ?? 0 },
    { label: "Portals", value: data?.portals_total ?? 0 },
    { label: "Total requests (24h)", value: data?.requests_24h ?? 0 },
    { label: "Official Ahrefs (24h)", value: official },
    { label: "Server cache (24h)", value: serverCache },
    { label: "Credits (24h)", value: data?.credits_24h ?? 0 },
    { label: "Errors (24h)", value: data?.errors_24h ?? 0 },
    { label: "Accounts total", value: data?.accounts_total ?? 0 },
  ]

  return (
    <>
      <PageHeader
        title="Ahrefs Bar"
        description="Manage token pools, portals, credit defaults, and usage for the ToolsMandi Ahrefs toolbar."
      />
      {loading && !data ? (
        <div className="flex justify-center py-16"><Spinner /></div>
      ) : (
        <>
          <p className="mb-3 text-sm text-muted-foreground">
            Last 24h: <span className="font-medium text-foreground">Official</span> = fetched from Ahrefs;
            {" "}
            <span className="font-medium text-foreground">Server cache</span> = served from our backup/cache.
            {session?.role === "reseller" ? " Showing only your reseller data." : " Master sees all resellers combined."}
          </p>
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
