// Calistirma: cd web && node --test server/lib/auth-origin.test.ts
// Better Auth'un (gercek trustedOriginList ile) cerezli durum-degistiren POST isteklerinde Origin/Referer'i
// zorlayip zorlamadigini sinar: tunel alt alanlari (<etiket>.<platform>) ve icerik alani
// Origin'i REDDEDILMELI. Gercek DB gerekmez: memory adapter.
import { test } from "node:test"
import assert from "node:assert/strict"
import { betterAuth } from "better-auth"
import { memoryAdapter } from "better-auth/adapters/memory"
import { trustedOriginList } from "./trusted-origins.ts"

const PANEL = "https://panel.zorven.app"
const env = { NODE_ENV: "production", PLATFORM_DOMAIN: "zorven.app", BETTER_AUTH_URL: PANEL }

function makeAuth() {
  return betterAuth({
    database: memoryAdapter({ user: [], session: [], account: [], verification: [] }),
    secret: "test-secret-test-secret-test-secret-1234",
    baseURL: PANEL,
    trustedOrigins: trustedOriginList(env),
    emailAndPassword: { enabled: true, requireEmailVerification: false },
  })
}

async function login(auth: ReturnType<typeof makeAuth>): Promise<string> {
  const su = await auth.handler(new Request(`${PANEL}/api/auth/sign-up/email`, {
    method: "POST", headers: { "content-type": "application/json", origin: PANEL },
    body: JSON.stringify({ email: "a@example.test", password: "parola-12345", name: "A" }),
  }))
  assert.equal(su.status, 200)
  const cookies = su.headers.getSetCookie().map(c => c.split(";")[0]).join("; ")
  assert.ok(cookies.includes("session_token"), "oturum cerezi bekleniyordu")
  return cookies
}

test("guvenilir liste tunel alanlarini ICERMEZ", () => {
  const l = trustedOriginList(env)
  assert.ok(l.includes(PANEL) && l.includes("https://zorven.app"))
  for (const o of l) {
    assert.ok(!o.includes("tunnels.example.test"), o)
    assert.ok(!/^https:\/\/[a-z0-9-]+\.zorven\.app$/.test(o) || ["www", "panel", "app"].includes(o.split(".")[0]!.slice(8)), o)
  }
})

test("Better Auth: cerezli POST yabanci/tunel Origin'i ile reddedilir, panel Origin'i ile gecer", async () => {
  const auth = makeAuth()
  const cookie = await login(auth)
  const post = (origin: string | null, extra: Record<string, string> = {}) => auth.handler(new Request(`${PANEL}/api/auth/update-user`, {
    method: "POST",
    headers: { "content-type": "application/json", cookie, ...(origin ? { origin } : {}), ...extra },
    body: JSON.stringify({ name: "B" }),
  }))
  assert.equal((await post(PANEL)).status, 200, "panel Origin'i gecmeli")
  for (const bad of [
    "https://blog.tunnels.example.test", // ayri alan adi
    "https://blog.zorven.app", // bugunku yerlesim: <etiket>.<platform>
    "https://evil--acme.zorven.app", // tunel alt alani
    "https://kisa.zorven.dev", // kiraci icerik alani (ZORVEN_TUNNEL_DOMAIN): tunel adi
    "https://evil--acme.zorven.dev", // kapsamli ad icerik alaninda
    "https://panel.zorven.dev", // panel taklidi icerik alaninda
    "https://zorven.dev",
    "https://evil.example",
    "null",
  ]) {
    const r = await post(bad)
    assert.equal(r.status, 403, `${bad} reddedilmeli (gelen ${r.status})`)
  }
  // Referer ile de ayni: Origin yoksa Referer denetlenir
  const rr = await post(null, { referer: "https://blog.tunnels.example.test/form" })
  assert.equal(rr.status, 403, `Referer tunel alani reddedilmeli (gelen ${rr.status})`)
})

test("Better Auth: cerezli POST Origin/Referer OLMADAN reddedilir; text/plain basit istek 415", async () => {
  const auth = makeAuth()
  const cookie = await login(auth)
  const r = await auth.handler(new Request(`${PANEL}/api/auth/sign-out`, {
    method: "POST", headers: { "content-type": "application/json", cookie }, body: "{}",
  }))
  assert.equal(r.status, 403, `Origin'siz cerezli POST reddedilmeli (gelen ${r.status})`)
  const t = await auth.handler(new Request(`${PANEL}/api/auth/sign-out`, {
    method: "POST", headers: { "content-type": "text/plain", cookie, origin: PANEL }, body: "{}",
  }))
  assert.equal(t.status, 415, `text/plain reddedilmeli (gelen ${t.status})`)
})
