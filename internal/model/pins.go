package model

// PinKeyPool lists safe single-character shortcut keys compatible with Maccy,
// excluding reserved system keys (a, q, v, w, z, ',', '`').
var PinKeyPool = []string{
	"b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l",
	"m", "n", "o", "p", "r", "s", "t", "u", "x", "y",
	"[", "]", ";", "'", ".", "/", "-", "=", "\\",
}

// IsSupportedPinKey reports whether key belongs to PinKeyPool.
func IsSupportedPinKey(key string) bool {
	for _, k := range PinKeyPool {
		if k == key {
			return true
		}
	}
	return false
}

// NextAvailablePin picks the first unused pin key from PinKeyPool.
// Returns "" if every key is currently assigned.
func NextAvailablePin(used map[string]bool) string {
	for _, k := range PinKeyPool {
		if !used[k] {
			return k
		}
	}
	return ""
}
