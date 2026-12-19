import assert from "node:assert/strict"
import test from "node:test"
import { catalogLimits, toolUsesPerMinute } from "./tool-limits.ts"

test("per-minute field is only for Semrush and Ahrefs", () => {
  assert.equal(toolUsesPerMinute("Semrush"), true)
  assert.equal(toolUsesPerMinute("Ahrefs"), true)
  assert.equal(toolUsesPerMinute("Ahrefs with cache"), true)
  assert.equal(toolUsesPerMinute("ImgUpscaler"), false)
  assert.equal(toolUsesPerMinute("Digen"), false)
  assert.equal(toolUsesPerMinute("Canva"), false)
  assert.equal(toolUsesPerMinute("ChatGPT"), false)
})

test("catalog meters hide the per-minute key", () => {
  const limits = catalogLimits([
    { key: "credits", label: "Credits", reset_days: 1 },
    { key: "per_min_limit", label: "Requests per minute", reset_days: 0 },
  ])
  assert.deepEqual(limits.map((item) => item.key), ["credits"])
})
