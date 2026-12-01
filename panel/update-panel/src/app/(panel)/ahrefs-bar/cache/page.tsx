"use client"

import { useState } from "react"
import { Trash2Icon } from "lucide-react"

import { useAuth } from "@/components/auth-provider"
import { PageHeader } from "@/components/page-header"
import { Button } from "@/components/ui/button"
import { Card, CardContent } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { deleteAhrefsBarCache, listAhrefsBarCache } from "@/lib/api/client"
import type { AhrefsBarCacheEntry } from "@/lib/api/types"

function formatWhen(unix: number) {
  if (!unix) return "—"
  try {
    return new Date(unix * 1000).toLocaleString(undefined, {
      month: "short",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
    })
  } catch {
    return "—"
  }
}

function CacheTab({
  kind,
  isMaster,
}: {
  kind: "url" | "keyword"
  isMaster: boolean
}) {
  const [query, setQuery] = useState("")
  const [country, setCountry] = useState("us")
  const [items, setItems] = useState<AhrefsBarCacheEntry[]>([])
  const [searched, setSearched] = useState(false)
  const [enabled, setEnabled] = useState(true)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState("")
  const [deleting, setDeleting] = useState<string | null>(null)

  const onSearch = async () => {
    const q = query.trim()
    if (!q) {
      setError(kind === "url" ? "Enter an exact domain or URL" : "Enter an exact keyword")
      setItems([])
      setSearched(false)
      return
    }
    setLoading(true)
    setError("")
    setSearched(true)
    try {
      const co = country.trim() || "us"
      const data = await listAhrefsBarCache({
        kind,
        q,
        country: kind === "keyword" ? co : undefined,
        limit: 1,
      })
      setEnabled(data.enabled !== false)
      setItems(data.items || [])
      if (data.error) setError(data.error)
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to search cache")
      setItems([])
    } finally {
      setLoading(false)
    }
  }

  const onClear = () => {
    setQuery("")
    setItems([])
    setSearched(false)
    setError("")
  }

  const onDelete = async (row: AhrefsBarCacheEntry) => {
    if (!isMaster) return
    const label = row.display || row.key || row.hex
    if (!window.confirm(`Delete cache entry?\n${label}`)) return
    const id = row.hex || row.key
    setDeleting(id)
    try {
      await deleteAhrefsBarCache({
        kind,
        hex: row.hex,
        shard: row.shard,
      })
      setItems((prev) => prev.filter((x) => x.hex !== row.hex))
    } catch (e) {
      setError(e instanceof Error ? e.message : "Delete failed")
    } finally {
      setDeleting(null)
    }
  }

  const placeholder =
    kind === "url"
      ? "example.com"
      : "keyword (or uk|keyword)"

  return (
    <div className="space-y-4">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
        {kind === "keyword" && (
          <div className="w-full sm:w-24">
            <div className="mb-1 text-xs text-muted-foreground">Country</div>
            <Input
              value={country}
              onChange={(e) => setCountry(e.target.value)}
              placeholder="us"
              onKeyDown={(e) => e.key === "Enter" && void onSearch()}
            />
          </div>
        )}
        <div className="min-w-0 flex-1">
          <div className="mb-1 text-xs text-muted-foreground">Exact match only</div>
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={placeholder}
            onKeyDown={(e) => e.key === "Enter" && void onSearch()}
          />
        </div>
        <div className="flex gap-2">
          <Button type="button" onClick={() => void onSearch()} disabled={loading}>
            Search
          </Button>
          {searched ? (
            <Button type="button" variant="outline" onClick={onClear} disabled={loading}>
              Clear
            </Button>
          ) : null}
        </div>
      </div>

      {enabled === false ? (
        <p className="text-sm text-muted-foreground">File cache is off on bar-api.</p>
      ) : null}
      {error ? <p className="text-sm text-destructive">{error}</p> : null}

      {loading ? (
        <div className="flex justify-center py-12">
          <Spinner />
        </div>
      ) : !searched ? (
        <Card>
          <CardContent className="py-10 text-center text-sm text-muted-foreground">
            Search an exact {kind === "url" ? "domain" : "keyword"} to check if it is cached.
          </CardContent>
        </Card>
      ) : items.length === 0 ? (
        <Card>
          <CardContent className="py-10 text-center text-sm text-muted-foreground">
            Not in cache.
          </CardContent>
        </Card>
      ) : (
        <div className="overflow-x-auto rounded-xl border">
          <table className="w-full min-w-[640px] text-left text-sm">
            <thead className="border-b bg-muted/40 text-muted-foreground">
              <tr>
                <th className="px-3 py-2 font-medium">{kind === "url" ? "Domain / URL" : "Keyword"}</th>
                <th className="px-3 py-2 font-medium">Fetched</th>
                <th className="px-3 py-2 font-medium">Last used</th>
                <th className="px-3 py-2 font-medium">Source</th>
                <th className="px-3 py-2 font-medium">Size</th>
                {isMaster ? <th className="px-3 py-2 font-medium"> </th> : null}
              </tr>
            </thead>
            <tbody>
              {items.map((row) => (
                <tr key={row.hex} className="border-b last:border-0">
                  <td className="px-3 py-2 font-mono text-xs break-all">{row.display || row.key || row.hex}</td>
                  <td className="px-3 py-2 whitespace-nowrap">{formatWhen(row.fetched_at)}</td>
                  <td className="px-3 py-2 whitespace-nowrap">{formatWhen(row.last_used)}</td>
                  <td className="px-3 py-2">{row.source || "—"}</td>
                  <td className="px-3 py-2 tabular-nums">{row.approx_bytes || 0} B</td>
                  {isMaster ? (
                    <td className="px-3 py-2 text-right">
                      <Button
                        type="button"
                        size="sm"
                        variant="ghost"
                        disabled={deleting === (row.hex || row.key)}
                        onClick={() => void onDelete(row)}
                        aria-label="Delete"
                      >
                        <Trash2Icon className="size-4 text-destructive" />
                      </Button>
                    </td>
                  ) : null}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}

export default function AhrefsBarCachePage() {
  const { session } = useAuth()
  const isMaster = session?.role === "master"
  const [tab, setTab] = useState("domains")

  return (
    <>
      <PageHeader
        title="File cache"
        description="Search exact domain or keyword to check cache."
      />
      <Tabs value={tab} onValueChange={setTab}>
        <TabsList>
          <TabsTrigger value="domains">Domains</TabsTrigger>
          <TabsTrigger value="keywords">Keywords</TabsTrigger>
        </TabsList>
        <TabsContent value="domains" className="mt-4">
          <CacheTab kind="url" isMaster={!!isMaster} />
        </TabsContent>
        <TabsContent value="keywords" className="mt-4">
          <CacheTab kind="keyword" isMaster={!!isMaster} />
        </TabsContent>
      </Tabs>
      {!isMaster ? (
        <p className="mt-4 text-xs text-muted-foreground">View only — delete is master/admin.</p>
      ) : null}
    </>
  )
}
