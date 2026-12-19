type LimitDef = {
  key: string
  label: string
  reset_days: number
}

export function toolUsesPerMinute(name: string | undefined) {
  const value = (name ?? "").toLowerCase()
  return value.includes("semrush") || value.includes("ahrefs")
}

export function catalogLimits(limits: LimitDef[] | undefined) {
  return (Array.isArray(limits) ? limits : []).filter((item) => item.key !== "per_min_limit")
}

export function perMinuteLabel(name: string | undefined) {
  return (name ?? "").toLowerCase().includes("ahrefs") ? "Credits per minute" : "Searches per minute"
}
