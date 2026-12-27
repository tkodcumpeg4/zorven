//go:build linux

package agent

import (
	"time"

	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

// GNOME Wayland uzaktan girdi: XTEST yalniz XWayland pencerelerine ulasir; burada girdi, ekran yayiniyla AYNI
// Mutter RemoteDesktop oturumundan verilir (yerel Wayland pencereleri dahil tum masaustu). Oturum yalniz biri
// ekrani izlerken aciktir; kapaliyken girdi uygulanmaz.

func mutterApplyInput(msg protocol.ScreenInput, rect displayRect) inputResult {
	m := &mutter
	m.mu.Lock()
	open := m.session != nil
	st := m.streamForLocked(rect)
	if open {
		m.lastUse = time.Now()
	}
	m.mu.Unlock()
	if !open || st == nil {
		return inputResult{State: protocol.InputStateNoSession, Detail: "Wayland: ekran yayini oturumu acik degil"}
	}
	call := func(method string, args ...any) inputResult {
		if err := m.notify(method, args...); err != nil {
			return inputResult{State: protocol.InputStateError, Detail: "Mutter " + method + ": " + err.Error()}
		}
		return inputResult{State: protocol.InputStateOK}
	}
	move := func() inputResult {
		x := clampUnit(msg.X) * float64(max(st.w-1, 0))
		y := clampUnit(msg.Y) * float64(max(st.h-1, 0))
		return call("NotifyPointerMotionAbsolute", string(st.path), x, y)
	}
	res := inputResult{State: protocol.InputStateOK}
	switch msg.Kind {
	case "mousemove":
		res = res.merge(move())
	case "mousedown":
		res = res.merge(move()).merge(call("NotifyPointerButton", mutterButton(msg.Button), true))
	case "mouseup":
		res = res.merge(move()).merge(call("NotifyPointerButton", mutterButton(msg.Button), false))
	case "wheel":
		if n := wheelClicks(msg.DeltaY, msg.DeltaMode); n > 0 {
			res = res.merge(call("NotifyPointerAxisDiscrete", mutterAxisV, int32(pickX(msg.DeltaY > 0, n, -n))))
		}
		if n := wheelClicks(msg.DeltaX, msg.DeltaMode); n > 0 {
			res = res.merge(call("NotifyPointerAxisDiscrete", mutterAxisH, int32(pickX(msg.DeltaX > 0, n, -n))))
		}
	case "keydown", "keyup":
		sym, ok := mutterKeysym(msg.Key, msg.Code, msg.Ctrl || msg.Alt || msg.Meta)
		if !ok {
			return noKeysym(msg)
		}
		res = res.merge(call("NotifyKeyboardKeysym", sym, msg.Kind == "keydown"))
	case protocol.InputKindText:
		for _, r := range msg.Key {
			sym := runeKeysym(r)
			if sym == 0 {
				res = res.merge(inputResult{State: protocol.InputStateError, Detail: "karakter icin keysym yok"})
				continue
			}
			res = res.merge(call("NotifyKeyboardKeysym", sym, true))
			time.Sleep(mutterKeyGap)
			res = res.merge(call("NotifyKeyboardKeysym", sym, false))
		}
	}
	return res
}
