"use client"

import { useState } from "react"
import { Controller, useForm } from "react-hook-form"
import { zodResolver } from "@hookform/resolvers/zod"
import { z } from "zod"

import { useAuth } from "@/components/auth-provider"
import { ChoiceSelect } from "@/components/choice-select"
import { DataTable, type DataColumn } from "@/components/data-table"
import { FormOverlay } from "@/components/form-overlay"
import { PageHeader } from "@/components/page-header"
import { StatusBadge } from "@/components/status-badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent } from "@/components/ui/card"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { useResource } from "@/hooks/use-resource"
import {
  assignAhrefsBarSessionSticky,
  listAhrefsBarAccounts,
  listAhrefsBarSessions,
} from "@/lib/api/client"
import type { AhrefsBarSession } from "@/lib/api/types"
import { useListPage } from "@/lib/page-size"
import { runMutation } from "@/lib/mutate"

const schema = z.object({
  account_id: z.string().min(1, "Choose an account"),
  force: z.boolean(),
})

type FormValues = z.infer<typeof schema>

function formatWhen(iso: string) {
  if (!iso) return "—"
  try {
    const d = new Date(iso.endsWith("Z") || iso.includes("+") ? iso : iso.replace(" ", "T") + "Z")
    if (Number.isNaN(d.getTime())) return iso
    return d.toLocaleString(undefined, {
      month: "short",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
    })
  } catch {
    return iso
  }
}

export default function AhrefsBarSessionsPage() {
  const { session } = useAuth()
  const [query, setQuery] = useState("")
  const { page, setPage, pageSize } = useListPage()
  const { data, loading, reload } = useResource(
    `ab-sessions-${session?.role ?? "none"}-${page}-${pageSize}-${query}`,
    () => listAhrefsBarSessions({ page, pageSize, query }),
  )
  const [assigning, setAssigning] = useState<AhrefsBarSession | null>(null)

  const rows = data?.items ?? []

  const columns: DataColumn<AhrefsBarSession>[] = [
    {
      id: "user",
      header: "User",
      cell: (row) => (
        <div>
          <div className="font-medium">{row.amember_login || row.name || "—"}</div>
          {row.email ? <div className="text-xs text-muted-foreground">{row.email}</div> : null}
        </div>
      ),
      sortValue: (row) => row.amember_login || row.name,
    },
    {
      id: "portal",
      header: "Portal",
      cell: (row) => <span className="font-mono text-xs">{row.portal_url || "—"}</span>,
      sortValue: (row) => row.portal_url,
    },
    {
      id: "sticky",
      header: "Assigned account",
      cell: (row) => {
        if (!row.sticky_account_id) {
          return <span className="text-muted-foreground">Auto (RR)</span>
        }
        return (
          <div className="space-y-1">
            <div className="font-medium">
              {row.sticky_account_name || `Account #${row.sticky_account_id}`}
            </div>
            <div className="flex flex-wrap items-center gap-2">
              {row.sticky_account_status ? <StatusBadge status={row.sticky_account_status} /> : null}
              {row.sticky_live ? (
                <span className="text-xs text-emerald-600">sticky live</span>
              ) : (
                <span className="text-xs text-amber-600">sticky expired</span>
              )}
            </div>
            {row.sticky_account_error ? (
              <div className="max-w-[14rem] truncate font-mono text-[11px] text-muted-foreground" title={row.sticky_account_error}>
                {row.sticky_account_error}
              </div>
            ) : null}
          </div>
        )
      },
      sortValue: (row) => row.sticky_account_name || String(row.sticky_account_id),
    },
    {
      id: "seen",
      header: "Last seen",
      cell: (row) => formatWhen(row.last_seen),
      sortValue: (row) => row.last_seen,
    },
    {
      id: "expires",
      header: "Session expires",
      cell: (row) => formatWhen(row.expires_at),
      sortValue: (row) => row.expires_at,
    },
    {
      id: "token",
      header: "Token",
      cell: (row) => <span className="font-mono text-xs text-muted-foreground">{row.token_mask}</span>,
    },
    {
      id: "actions",
      header: "Actions",
      cell: (row) => (
        <Button variant="outline" size="sm" onClick={() => setAssigning(row)}>
          Assign
        </Button>
      ),
    },
  ]

  return (
    <>
      <PageHeader
        title="Ahrefs Bar sessions"
        description="Current live session only (one per user, last seen within ~30 min). Idle sessions drop automatically. Assign pins a pool account; Force reactivates bad tokens for testing."
      />
      <Field className="max-w-md">
        <FieldLabel htmlFor="ab-sess-q">Search</FieldLabel>
        <Input
          id="ab-sess-q"
          value={query}
          placeholder="Login, email, portal…"
          onChange={(e) => {
            setQuery(e.target.value)
            setPage(1)
          }}
        />
      </Field>
      <Card className="mt-4">
        <CardContent>
          <DataTable
            rows={rows}
            columns={columns}
            rowKey={(row) => row.token}
            loading={loading}
            paging={{
              page: data?.page ?? page,
              total: data?.total ?? 0,
              pageSize,
              onPageChange: setPage,
            }}
            resetKey={query}
            emptyTitle={query ? "No matches" : "No live sessions"}
            emptyDescription="Sessions appear after a user unlocks the toolbar via aMember / tm-check."
          />
        </CardContent>
      </Card>
      <FormOverlay
        open={Boolean(assigning)}
        onOpenChange={(next) => {
          if (!next) setAssigning(null)
        }}
        title="Assign pool account"
        description="Pin this toolbar session to one Ahrefs account. Use Force to reactivate a bad/cooldown account for testing."
      >
        {assigning ? (
          <AssignForm
            key={assigning.token}
            session={assigning}
            onDone={async () => {
              setAssigning(null)
              reload()
            }}
          />
        ) : null}
      </FormOverlay>
    </>
  )
}

function AssignForm({
  session,
  onDone,
}: {
  session: AhrefsBarSession
  onDone: () => Promise<void>
}) {
  const { data, loading } = useResource(`ab-assign-acc-${session.reseller_id}`, () =>
    listAhrefsBarAccounts({
      page: 1,
      pageSize: 200,
      query: "",
      status: "all",
      resellerId: session.reseller_id,
    }),
  )
  const choices = data?.items ?? []
  const form = useForm<FormValues>({
    resolver: zodResolver(schema),
    defaultValues: {
      account_id: String(session.sticky_account_id || 0),
      force: false,
    },
  })

  async function onSubmit(values: FormValues) {
    const accountId = Number(values.account_id) || 0
    const ok = await runMutation(
      () =>
        assignAhrefsBarSessionSticky({
          token: session.token,
          account_id: accountId,
          force: values.force && accountId > 0,
        }),
      accountId ? "Account assigned" : "Sticky cleared — back to auto",
    )
    if (ok) await onDone()
  }

  return (
    <form onSubmit={form.handleSubmit(onSubmit)}>
      <FieldGroup>
        <p className="text-sm text-muted-foreground">
          User <span className="font-medium text-foreground">{session.amember_login || session.name}</span>
          {session.portal_url ? (
            <>
              {" "}
              · <span className="font-mono text-xs">{session.portal_url}</span>
            </>
          ) : null}
        </p>
        <Field data-invalid={Boolean(form.formState.errors.account_id) || undefined}>
          <FieldLabel htmlFor="ab-sticky-account">Pool account</FieldLabel>
          <Controller
            control={form.control}
            name="account_id"
            render={({ field }) => (
              <ChoiceSelect
                id="ab-sticky-account"
                value={field.value}
                onValueChange={field.onChange}
                items={[
                  { label: "Auto-switch (clear sticky)", value: "0" },
                  ...choices.map((account) => ({
                    label: `${account.name} · ${account.status}${account.last_error ? ` · ${account.last_error}` : ""}`,
                    value: String(account.id),
                  })),
                ]}
              />
            )}
          />
          <FieldError errors={[form.formState.errors.account_id]} />
          {loading ? <Spinner /> : null}
        </Field>
        <Field>
          <label className="flex items-start gap-2 text-sm">
            <Controller
              control={form.control}
              name="force"
              render={({ field }) => (
                <input
                  type="checkbox"
                  className="mt-1"
                  checked={field.value}
                  onChange={(e) => field.onChange(e.target.checked)}
                />
              )}
            />
            <span>
              Force — reactivate bad/cooldown/disabled account so sticky can use it for testing
              <FieldDescription>
                After assign, open the toolbar and Refresh. Check Usage logs for that account id / failover rows.
              </FieldDescription>
            </span>
          </label>
        </Field>
        <Button type="submit" disabled={form.formState.isSubmitting}>
          {form.formState.isSubmitting ? <Spinner data-icon="inline-start" /> : null}
          Save assignment
        </Button>
      </FieldGroup>
    </form>
  )
}
