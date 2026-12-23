"use client"

import { useEffect, useState } from "react"

import { ChoiceSelect } from "@/components/choice-select"
import { DataTable, type DataColumn } from "@/components/data-table"
import { FormOverlay } from "@/components/form-overlay"
import { PageHeader } from "@/components/page-header"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent } from "@/components/ui/card"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { useResource } from "@/hooks/use-resource"
import { listMyAutomation, listMyAutomationLogs, runMyAutomation, saveMyAutomationLogin } from "@/lib/api/client"
import type { MyAutomationLog, MyAutomationTool } from "@/lib/api/types"
import { formatIst } from "@/lib/format"
import { runMutation } from "@/lib/mutate"
import { useListPage } from "@/lib/page-size"

function status(row: MyAutomationTool) {
  if (row.running) return <Badge variant="secondary">Running</Badge>
  if (!row.enabled) return <Badge variant="outline">Off</Badge>
  if (row.last_result === "ok") return <Badge variant="secondary">Working</Badge>
  if (row.last_result === "failed") return <Badge variant="destructive">Failed</Badge>
  return <Badge variant="outline">Not run yet</Badge>
}

export default function MyAutomationPage() {
  const tools = useResource("my-automation", listMyAutomation)
  const [jobId, setJobId] = useState("all")
  const [level, setLevel] = useState("all")
  const { page, setPage, pageSize } = useListPage()
  const logs = useResource(`my-automation-logs-${page}-${pageSize}-${jobId}-${level}`, () =>
    listMyAutomationLogs({
      page,
      pageSize,
      jobId: jobId === "all" ? undefined : Number(jobId),
      level: level === "all" ? undefined : level,
    }),
  )
  const [editing, setEditing] = useState<MyAutomationTool | null>(null)
  const [starting, setStarting] = useState(0)
  const rows = tools.data?.items ?? []
  const running = rows.some((row) => row.running)
  const reloadTools = tools.reload
  const reloadLogs = logs.reload

  useEffect(() => {
    if (!running) return
    const timer = setInterval(() => {
      reloadTools()
      reloadLogs()
    }, 3000)
    return () => clearInterval(timer)
  }, [running, reloadTools, reloadLogs])

  const columns: DataColumn<MyAutomationTool>[] = [
    {
      id: "tool",
      header: "Tool",
      cell: (row) => (
        <div className="flex flex-col">
          <span>{row.tool}</span>
          <span className="text-sm text-muted-foreground">{row.domain}</span>
        </div>
      ),
      sortValue: (row) => row.tool,
    },
    {
      id: "login",
      header: "Login",
      cell: (row) =>
        row.can_edit ? (
          row.username || "Not set"
        ) : (
          <span className="text-sm text-muted-foreground">{row.lock_reason}</span>
        ),
    },
    { id: "status", header: "Status", cell: status },
    {
      id: "last",
      header: "Last run",
      cell: (row) => (row.last_run_at ? formatIst(row.last_run_at) : "—"),
      sortValue: (row) => row.last_run_at,
    },
    { id: "details", header: "Result", cell: (row) => row.last_reason || "—" },
    {
      id: "actions",
      header: "Actions",
      cell: (row) => (
        <div className="flex flex-wrap gap-3">
          {row.can_edit ? (
            <Button variant="outline" size="sm" disabled={row.running} onClick={() => setEditing(row)}>
              Update login
            </Button>
          ) : null}
          <Button
            size="sm"
            disabled={!row.enabled || row.running || starting === row.id}
            onClick={() => {
              setStarting(row.id)
              void runMutation(() => runMyAutomation(row.id), "Started").then(() => {
                setStarting(0)
                reloadTools()
                reloadLogs()
              })
            }}
          >
            {row.running ? <Spinner data-icon="inline-start" /> : null}
            {row.running ? "Running" : "Run now"}
          </Button>
        </div>
      ),
    },
  ]

  const logColumns: DataColumn<MyAutomationLog>[] = [
    { id: "time", header: "Time", cell: (row) => formatIst(row.created_at), sortValue: (row) => row.created_at },
    { id: "tool", header: "Tool", cell: (row) => row.tool, sortValue: (row) => row.tool },
    {
      id: "level",
      header: "Level",
      cell: (row) => <Badge variant={row.level === "error" ? "destructive" : "secondary"}>{row.level}</Badge>,
      sortValue: (row) => row.level,
    },
    { id: "details", header: "Message", cell: (row) => row.message },
  ]

  return (
    <>
      <PageHeader
        title="Auto login"
        description="Your tools that log in again by themselves. Update the login here, then press Run now."
      />
      <Card>
        <CardContent>
          <DataTable
            rows={rows}
            columns={columns}
            rowKey={(row) => row.id}
            loading={tools.loading && !tools.data}
            emptyTitle="No auto login"
            emptyDescription="Ask the admin to turn on auto login for your tool."
          />
        </CardContent>
      </Card>
      <h2 className="text-base font-medium">Logs from the last 3 hours</h2>
      <div className="flex flex-col gap-3 md:flex-row md:flex-wrap md:items-end">
        <Field className="md:w-64">
          <FieldLabel htmlFor="my-log-tool">Tool</FieldLabel>
          <ChoiceSelect
            id="my-log-tool"
            value={jobId}
            onValueChange={(value) => {
              setJobId(value)
              setPage(1)
            }}
            items={[
              { label: "All tools", value: "all" },
              ...rows.map((row) => ({ label: row.tool, value: String(row.id) })),
            ]}
          />
        </Field>
        <Field className="md:w-48">
          <FieldLabel htmlFor="my-log-level">Level</FieldLabel>
          <ChoiceSelect
            id="my-log-level"
            value={level}
            onValueChange={(value) => {
              setLevel(value)
              setPage(1)
            }}
            items={[
              { label: "All levels", value: "all" },
              { label: "Info", value: "info" },
              { label: "Error", value: "error" },
            ]}
          />
        </Field>
      </div>
      <Card>
        <CardContent>
          <DataTable
            rows={logs.data?.items ?? []}
            columns={logColumns}
            rowKey={(row) => row.id}
            loading={logs.loading && !logs.data}
            paging={{
              page: logs.data?.page ?? page,
              total: logs.data?.total ?? 0,
              pageSize,
              onPageChange: setPage,
            }}
            resetKey={`${jobId}-${level}`}
            emptyTitle="No logs"
            emptyDescription="Logs show up after a run."
          />
        </CardContent>
      </Card>
      <FormOverlay
        open={Boolean(editing)}
        onOpenChange={(open) => {
          if (!open) setEditing(null)
        }}
        title="Update login"
        description={editing ? `Login used for ${editing.tool}.` : ""}
      >
        {editing ? (
          <LoginForm
            key={editing.id}
            tool={editing}
            onDone={(saved) => {
              setEditing(null)
              if (saved) {
                reloadTools()
                reloadLogs()
              }
            }}
          />
        ) : null}
      </FormOverlay>
    </>
  )
}

function LoginForm({ tool, onDone }: { tool: MyAutomationTool; onDone: (saved: boolean) => void }) {
  const [username, setUsername] = useState(tool.username)
  const [password, setPassword] = useState("")
  const [totpKey, setTotpKey] = useState("")
  const [clearTotp, setClearTotp] = useState(false)
  const [saving, setSaving] = useState(false)
  const newAccount = username.trim().toLowerCase() !== tool.username.trim().toLowerCase()
  const needPassword = newAccount || !tool.has_password

  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(event) => {
        event.preventDefault()
        setSaving(true)
        void runMutation(
          () =>
            saveMyAutomationLogin(tool.id, {
              username: username.trim(),
              password: password || undefined,
              totp_key: totpKey.trim() || undefined,
              clear_totp: clearTotp || undefined,
            }),
          "Login saved. Press Run now to use it.",
        ).then((ok) => {
          setSaving(false)
          if (ok) onDone(true)
        })
      }}
    >
      <FieldGroup>
        <Field>
          <FieldLabel htmlFor="my-login-username">{tool.needs_email ? "Login email" : "Username"}</FieldLabel>
          <Input
            id="my-login-username"
            type={tool.needs_email ? "email" : "text"}
            autoComplete="off"
            required
            value={username}
            onChange={(event) => setUsername(event.target.value)}
          />
        </Field>
        <Field>
          <FieldLabel htmlFor="my-login-password">Password</FieldLabel>
          <Input
            id="my-login-password"
            type="password"
            autoComplete="new-password"
            required={needPassword}
            value={password}
            onChange={(event) => setPassword(event.target.value)}
          />
          <FieldDescription>
            {needPassword ? "Enter the password of this account." : "Leave blank to keep the current password."}
          </FieldDescription>
        </Field>
        {tool.needs_email ? (
          <Field>
            <FieldLabel htmlFor="my-login-totp">2FA key (optional)</FieldLabel>
            <Input
              id="my-login-totp"
              type="password"
              autoComplete="off"
              placeholder="Base32 key or otpauth:// link"
              value={totpKey}
              onChange={(event) => setTotpKey(event.target.value)}
            />
            <FieldDescription>
              {tool.has_totp && !newAccount
                ? "A key is saved. Leave blank to keep it."
                : "Needed only if this account asks for an authenticator code."}
            </FieldDescription>
            {tool.has_totp && !newAccount ? (
              <label className="flex items-center gap-2 text-sm text-muted-foreground">
                <input type="checkbox" checked={clearTotp} onChange={(event) => setClearTotp(event.target.checked)} />
                Remove the saved 2FA key
              </label>
            ) : null}
          </Field>
        ) : null}
      </FieldGroup>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <Button type="button" variant="outline" onClick={() => onDone(false)}>
          Cancel
        </Button>
        <Button type="submit" disabled={saving}>
          {saving ? <Spinner data-icon="inline-start" /> : null}
          Save
        </Button>
      </div>
    </form>
  )
}
