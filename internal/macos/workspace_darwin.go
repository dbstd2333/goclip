//go:build darwin && !ios

package macos

// FrontmostApp returns the currently active macOS application's metadata.
func FrontmostApp() AppInfo {
	var info AppInfo
	withPool(func() {
		info = frontmostAppInPool()
	})
	return info
}

func frontmostAppInPool() AppInfo {
	ws := msgID(class("NSWorkspace"), sel("sharedWorkspace"))
	if ws == 0 {
		return AppInfo{}
	}
	app := msgID(ws, sel("frontmostApplication"))
	if app == 0 {
		return AppInfo{}
	}
	bundleID := goString(msgID(app, sel("bundleIdentifier")))
	name := goString(msgID(app, sel("localizedName")))
	var path string
	if u := msgID(app, sel("bundleURL")); u != 0 {
		path = goString(msgID(u, sel("path")))
	}
	return AppInfo{
		BundleID: bundleID,
		Name:     name,
		Path:     path,
	}
}

// ReadAppBundleID extracts CFBundleIdentifier from an .app bundle directory.
func ReadAppBundleID(appPath string) string {
	var bid string
	withPool(func() {
		bundle := msgIDArg(class("NSBundle"), sel("bundleWithPath:"), nsString(appPath))
		if bundle != 0 {
			bid = goString(msgID(bundle, sel("bundleIdentifier")))
		}
	})
	return bid
}
