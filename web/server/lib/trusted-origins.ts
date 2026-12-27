/**
 * Guvenilir origin listesi: BETTER_AUTH_URL, platform apex/www/panel/app ve
 * gelistirme localhost'lari (yalniz NODE_ENV!=production). Statik: istekten (Origin basligindan) TURETILMEZ.
 */
export function trustedOriginList(env: Record<string, string | undefined> = process.env): string[] {
  const list: string[] = []
  // Loopback origin'ler YALNIZ gelistirmede (uretimde bir saldirgan kendi
  // makinesindeki localhost'tan guvenilir origin gibi davranamasin).
  if (env.NODE_ENV !== "production") {
    list.push(
      "https://localhost:8443",
      "https://127.0.0.1:8443",
      "http://localhost:3000",
      "http://localhost:3002",
      "http://127.0.0.1:3000",
      "http://127.0.0.1:3002",
    )
  }
  if (env.BETTER_AUTH_URL) {
    try {
      list.push(new URL(env.BETTER_AUTH_URL).origin)
    } catch {
      // gecersiz URL: yok say (Better Auth baseURL'i zaten kendisi ekler)
    }
  }
  const pd = (env.PLATFORM_DOMAIN || "").trim().toLowerCase().replace(/\.$/, "")
  if (pd) {
    list.push(`https://${pd}`, `https://www.${pd}`, `https://panel.${pd}`, `https://app.${pd}`)
  }
  return [...new Set(list)]
}
