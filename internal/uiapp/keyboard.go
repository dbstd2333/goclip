package uiapp

import (
	"github.com/egoist/mygo/ui"

	"goclip/internal/model"
)

// FocusArea tracks logical keyboard navigation focus between search+list and the filter tab bar.
type FocusArea int

const (
	FocusSearchList FocusArea = iota
	FocusFilterBar
)

// handleKey implements the PRD v1.0 keyboard state machine.
// Returns true if the event was consumed and must not be forwarded to TextInput.
func (a *App) handleKey(mods ui.Modifiers, key ui.Key) bool {
	cleanMods := mods & (ui.Cmd | ui.Alt | ui.Ctrl | ui.Shift)

	// Cmd+, opens preferences.
	if cleanMods == ui.Cmd && key == ui.KeyComma {
		a.OpenSettings()
		return true
	}

	// Cmd+Alt+Backspace / Cmd+Alt+Delete clears unpinned history.
	if cleanMods == (ui.Cmd|ui.Alt) && (key == ui.KeyBackspace || key == ui.KeyDelete) {
		a.ClearHistory(false)
		return true
	}

	// Cmd+1..9 triggers visible unpinned items 0..8 directly.
	if cleanMods == ui.Cmd {
		if idx, ok := digitIndex(key); ok {
			a.triggerUnpinnedAt(idx, false)
			return true
		}
		if pinKey, ok := pinKeyForUIKey(key); ok {
			if a.triggerPinnedKey(pinKey, false) {
				return true
			}
		}
	}

	// Tab / Shift+Tab ALWAYS cycle filter tabs (even with non-empty query).
	if key == ui.KeyTab && (cleanMods == 0 || cleanMods == ui.Shift) {
		delta := 1
		if cleanMods == ui.Shift {
			delta = -1
		}
		a.cycleFilterTab(delta)
		return true
	}

	// Left / Right switch filter tabs when focus is on the filter bar OR query is empty.
	if (key == ui.KeyLeft || key == ui.KeyRight) && cleanMods == 0 {
		if a.focusArea.Peek() == FocusFilterBar || a.query.Peek() == "" {
			delta := -1
			if key == ui.KeyRight {
				delta = 1
			}
			a.cycleFilterTab(delta)
			return true
		}
		// Non-empty query and focus in search input: let TextInput move its caret.
		return false
	}

	// Up / Down (and Ctrl+P / Ctrl+N) navigate between filter bar and list items.
	if (key == ui.KeyUp && cleanMods == 0) || (key == ui.KeyP && cleanMods == ui.Ctrl) {
		if a.focusArea.Peek() == FocusFilterBar {
			return true
		}
		if a.selectedIndex() <= 0 {
			a.focusArea.Set(FocusFilterBar)
			a.cancelPreviewTimer()
			return true
		}
		a.moveSelection(-1)
		return true
	}
	if (key == ui.KeyDown && cleanMods == 0) || (key == ui.KeyN && cleanMods == ui.Ctrl) {
		if a.focusArea.Peek() == FocusFilterBar {
			a.focusArea.Set(FocusSearchList)
			a.selectFirst()
			return true
		}
		a.moveSelection(1)
		return true
	}

	// Enter executes default action; Alt+Enter executes alternate action (copy-only when auto-paste is default).
	if key == ui.KeyEnter && (cleanMods == 0 || cleanMods == ui.Alt) {
		a.activateSelected(cleanMods&ui.Alt != 0)
		return true
	}

	// Alt+P toggles pin on selected item.
	if cleanMods == ui.Alt && key == ui.KeyP {
		a.togglePinSelected()
		return true
	}

	// Alt+Backspace / Alt+Delete deletes selected item.
	if cleanMods == ui.Alt && (key == ui.KeyBackspace || key == ui.KeyDelete) {
		a.deleteSelected()
		return true
	}

	// Alt+Space (or Space with empty search) toggles manual preview panel.
	if key == ui.KeySpace && (cleanMods == ui.Alt || (cleanMods == 0 && a.query.Peek() == "")) {
		a.togglePreviewManual()
		return true
	}

	// Escape: close manually opened preview -> clear query -> hide main panel.
	if key == ui.KeyEscape && cleanMods == 0 {
		if a.previewManual {
			a.hidePreview()
			return true
		}
		if a.query.Peek() != "" {
			a.query.Set("")
			a.focusArea.Set(FocusSearchList)
			return true
		}
		a.hideMain()
		return true
	}

	return false
}

func (a *App) cycleFilterTab(delta int) {
	cur := int(a.activeTab.Peek())
	next := (cur + delta + model.FilterTabCount) % model.FilterTabCount
	a.activeTab.Set(model.FilterTab(next))
	a.selectFirst()
	a.scheduleAutoPreview()
}

func digitIndex(k ui.Key) (int, bool) {
	switch k {
	case ui.Key1:
		return 0, true
	case ui.Key2:
		return 1, true
	case ui.Key3:
		return 2, true
	case ui.Key4:
		return 3, true
	case ui.Key5:
		return 4, true
	case ui.Key6:
		return 5, true
	case ui.Key7:
		return 6, true
	case ui.Key8:
		return 7, true
	case ui.Key9:
		return 8, true
	default:
		return -1, false
	}
}

func pinKeyForUIKey(k ui.Key) (string, bool) {
	switch k {
	case ui.KeyB:
		return "b", true
	case ui.KeyC:
		return "c", true
	case ui.KeyD:
		return "d", true
	case ui.KeyE:
		return "e", true
	case ui.KeyF:
		return "f", true
	case ui.KeyG:
		return "g", true
	case ui.KeyH:
		return "h", true
	case ui.KeyI:
		return "i", true
	case ui.KeyJ:
		return "j", true
	case ui.KeyK:
		return "k", true
	case ui.KeyL:
		return "l", true
	case ui.KeyM:
		return "m", true
	case ui.KeyN:
		return "n", true
	case ui.KeyO:
		return "o", true
	case ui.KeyP:
		return "p", true
	case ui.KeyR:
		return "r", true
	case ui.KeyS:
		return "s", true
	case ui.KeyT:
		return "t", true
	case ui.KeyU:
		return "u", true
	case ui.KeyX:
		return "x", true
	case ui.KeyY:
		return "y", true
	case ui.KeyBracketLeft:
		return "[", true
	case ui.KeyBracketRight:
		return "]", true
	case ui.KeySemicolon:
		return ";", true
	case ui.KeyQuote:
		return "'", true
	case ui.KeyPeriod:
		return ".", true
	case ui.KeySlash:
		return "/", true
	case ui.KeyMinus:
		return "-", true
	case ui.KeyEqual:
		return "=", true
	case ui.KeyBackslash:
		return "\\", true
	default:
		return "", false
	}
}
