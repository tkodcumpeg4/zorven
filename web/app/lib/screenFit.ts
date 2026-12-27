/**
 * Ekran paylasimi: izleyicinin gosterebilecegi kadar piksel iste. Saf fonksiyonlar; DOM/Vue bagimliligi yok.
 *
 * Eskiden yayin, izleyicinin penceresi ne kadar kucuk olursa olsun varsayilan genislikte (1600 px) gelirdi:
 * 390 px genisligindeki bir telefon (3x ekran = 1170 fiziksel piksel) ya da yan menulu bir panel penceresi
 * gosteremeyecegi pikselleri indiriyordu. Kare boyutu piksel sayisiyla orantili oldugu icin bu, dar hatta
 * dogrudan kare hizindan ve gecikmeden yiyordu. Simdi "Otomatik" secenegi yayin genisligini sahnenin fiziksel
 * piksel genisligine (CSS genisligi x cihaz piksel orani) uydurur; pencere buyuyunce (tam ekran) yeniden ister.
 */

/** Genislik adimi: kucuk pencere oynamalarinda surekli yeni cozunurluk (tam kare) istenmesin. */
export const FIT_STEP = 160
/** En kucuk otomatik genislik. */
export const FIT_MIN = 640
/** Otomatik secimin tavani; daha fazlasi menuden acikca secilir (4K kaynakta kodlama yuku buyur). */
export const FIT_CAP = 1920
/** Sekme gizliyken istenen kare hizi (goruntu guncel kalsin ama hat mesgul edilmesin). */
export const HIDDEN_FPS = 1
/** Sekme bu kadar gizli kalinca kisitlamaya gecilir (hizli sekme degisimlerinde oynamasin). */
export const HIDDEN_DELAY_MS = 3000

/**
 * Sahnenin CSS genisligi ve cihaz piksel oranindan istenecek yayin genisligi: fiziksel piksel genisligi
 * bir ust adima yuvarlanir, [FIT_MIN, cap] araligina ve (biliniyorsa) kaynagin gercek genisligine kirpilir.
 * Sonuc cift sayidir. Gecersiz girdi icin 0 doner (cagiran otomatik secimi atlar).
 */
export function fitWidth(cssWidth: number, dpr: number, nativeW = 0, cap = FIT_CAP): number {
  if (!Number.isFinite(cssWidth) || cssWidth <= 0) return 0
  const ratio = Number.isFinite(dpr) && dpr > 0 ? Math.min(dpr, 4) : 1
  let w = Math.ceil((cssWidth * ratio) / FIT_STEP) * FIT_STEP
  w = Math.max(FIT_MIN, Math.min(w, cap))
  if (nativeW > 0) w = Math.min(w, nativeW)
  return Math.max(2, Math.floor(w / 2) * 2)
}
