import { beforeEach, describe, expect, it, vi } from "vitest"
import { flushPromises } from "@vue/test-utils"
import { createPinia, setActivePinia } from "pinia"
import { mountPage } from "@/test/mount"
import { useAuthStore } from "@/stores/auth"
import type { Snapshot, User } from "@/types"
import UnusualNote from "./UnusualNote.vue"

const { api } = vi.hoisted(() => ({ api: vi.fn() }))
vi.mock("@/services/api", () => ({ api, apiErrorMessage: (_e: unknown, fallback: string) => fallback }))

const snapshot = {
  id: "s1",
  unusual: { reasons: ["mostly_new_data"], new_data_percent: 97, usual_new_data_percent: 2, accepted_at: null },
} as unknown as Snapshot

function mountAs(role: "admin" | "user", s: Snapshot = snapshot) {
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().user = { id: "u1", role } as User
  return mountPage(UnusualNote, { pinia, props: { snapshot: s } })
}

describe("UnusualNote", () => {
  beforeEach(() => api.mockReset())

  it("says what is unusual, and only an admin can mark it as reviewed", async () => {
    const { wrapper } = await mountAs("user")
    expect(wrapper.text()).toContain("97% of the data is new, usually about 2%")
    expect(wrapper.find("button").exists()).toBe(false)
  })

  it("marks the snapshot as reviewed and hands the new one on", async () => {
    const { wrapper } = await mountAs("admin")
    expect(wrapper.find("a[href=\"/snapshots/s1/compare\"]").exists()).toBe(true)
    api.mockRejectedValueOnce(new Error("down"))
    await wrapper.get("button").trigger("click")
    await flushPromises()
    expect(wrapper.get("[role=alert].text-destructive").text()).toBe("Could not mark the snapshot as reviewed.")

    const reviewed = { ...snapshot, unusual: { ...snapshot.unusual!, accepted_at: "2026-12-29T10:00:00Z" } }
    api.mockResolvedValueOnce({ data: reviewed })
    await wrapper.get("button").trigger("click")
    await flushPromises()
    expect(api).toHaveBeenLastCalledWith("/api/v1/snapshots/s1/unusual/accept", { method: "POST" })
    expect(wrapper.emitted("reviewed")).toEqual([[reviewed]])
  })

  it("keeps a quiet line once reviewed", async () => {
    const { wrapper } = await mountAs("admin", { ...snapshot, unusual: { ...snapshot.unusual!, accepted_at: "2026-12-29T10:00:00Z" } })
    expect(wrapper.find("[data-testid=unusual-note]").exists()).toBe(false)
    expect(wrapper.get("[data-testid=unusual-reviewed]").text()).toContain("97% of the data is new")
  })
})
