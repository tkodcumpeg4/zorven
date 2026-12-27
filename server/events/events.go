// Package events, dashboard'a SSE ile gonderilen canli olaylari dagitir.
package events

import (
	"sync"
	"time"
)

// Olay tipleri — api_contract.md §1 ile ayni.
const (
	TypeClientConnected    = "client.connected"
	TypeClientDisconnected = "client.disconnected"
	TypeTunnelCreated      = "tunnel.created"
	TypeTunnelUpdated      = "tunnel.updated"
	TypeTunnelDeleted      = "tunnel.deleted"
	TypeRequestCompleted   = "request.completed"
)

// Event, tek bir SSE olayi.
type Event struct {
	Type string
	Data any
	// Tenant, olayin ait oldugu kiraci. SSE akisi yalnizca izleyenin etkin
	// kiracisiyla eslesen olaylari gonderir; bos kiracili olay HIC gonderilmez
	// (fail-closed: kapsamsiz olay capraz kiraci sizintisina donusmesin).
	Tenant string
}

// VisibleTo, olayin verilen kiraci tarafindan gorulup gorulemeyecegini soyler.
// Kiraci bilinmiyorsa (izleyen ya da olay tarafinda) olay gizlenir.
func (e Event) VisibleTo(viewerTenant string) bool {
	return viewerTenant != "" && e.Tenant != "" && e.Tenant == viewerTenant
}

// bufferPerSubscriber, abone basina tamponlanacak olay sayisi.
const bufferPerSubscriber = 64

// Broker, olaylari bagli tum dashboard'lara dagitir.
type Broker struct {
	mu   sync.RWMutex
	subs map[chan Event]struct{}

	dropped uint64 // yavas abone yuzunden dusurulen olay sayisi
	closed  bool   // Shutdown cagrildi: yeni aboneler kapali kanal alir
}

func New() *Broker {
	return &Broker{subs: make(map[chan Event]struct{})}
}

// Publish, olayi tum abonelere gonderir.
//
// GONDERIM BLOKLAMAZ: bir abone (or. ag'i yavas bir tarayici) okumakta
// geride kalirsa olay DUSURULUR. Aksi halde ingress sicak yolu bir
// tarayicinin hizina baglanirdi — tek yavas dashboard tum tuneli yavaslatirdi.
func (b *Broker) Publish(typ string, data any) {
	b.PublishTenant("", typ, data)
}

// PublishTenant, olayi kiraci etiketiyle yayinlar. Panel akisina gidecek her
// olay bu yolla yayinlanmalidir; etiketsiz olaylar SSE'de suzulur.
func (b *Broker) PublishTenant(tenant, typ string, data any) {
	e := Event{Type: typ, Data: data, Tenant: tenant}

	b.mu.RLock()
	defer b.mu.RUnlock()

	for ch := range b.subs {
		select {
		case ch <- e:
		default:
			b.dropped++
		}
	}
}

// Subscribe, yeni bir abone kanali ve onu kapatan fonksiyon doner.
// Cagiran, is bitince donen fonksiyonu MUTLAKA cagirmalidir.
func (b *Broker) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, bufferPerSubscriber)

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		close(ch)
		return ch, func() {}
	}
	b.subs[ch] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			// Shutdown kanali zaten kapatmis olabilir: yalniz hala kayitliysa kapat (cift kapatma panigi olmasin).
			if _, ok := b.subs[ch]; ok {
				delete(b.subs, ch)
				close(ch)
			}
			b.mu.Unlock()
		})
	}
}

// Shutdown, tum abone kanallarini kapatir ve yeni abonelikleri kapali kanalla yanitlar. Sunucu kapanirken cagrilir:
// SSE akislari (acik panel sekmeleri) hemen sonlanir. Aksi halde http.Server.Shutdown acik her akis icin kapanis
// suresinin tamamini (10 sn) bekliyordu. Tekrar cagirmak zararsizdir.
func (b *Broker) Shutdown() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	for ch := range b.subs {
		delete(b.subs, ch)
		close(ch)
	}
}

// Count, bagli abone sayisi.
func (b *Broker) Count() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subs)
}

// Dropped, yavas abone yuzunden dusurulen olay sayisi (teshis icin).
func (b *Broker) Dropped() uint64 {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.dropped
}

// Heartbeat araligi: SSE baglantilarini ara proxy'ler bosta kapatmasin diye
// periyodik yorum satiri gonderilir.
const HeartbeatInterval = 25 * time.Second
