// Hata bildirimlerinin yerlesim ile /bugs sayfasi arasinda paylasilan durumu: "yeni bildirim" penceresi,
// gonderim sayaci (sayfa listeyi yeniler) ve menudeki okunmamis rozeti.
const showModal = ref(false)
const sentTick = ref(0)
const unreadMine = ref(0)
const unreadAdmin = ref(0)

export function useBugReports() {
  const api = useApi()
  const { platformAdmin } = useAuth()
  const unread = computed(() => unreadMine.value + (platformAdmin.value ? unreadAdmin.value : 0))
  async function refreshUnread() {
    try {
      const r = await api.getBugUnreadCount()
      unreadMine.value = r.mine ?? 0
      unreadAdmin.value = r.admin ?? 0
    } catch {
      // Rozet yardimci bilgidir; alinamazsa eski deger kalir.
    }
  }
  return { showModal, sentTick, unread, refreshUnread }
}
