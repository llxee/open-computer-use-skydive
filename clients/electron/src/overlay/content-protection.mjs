// Fail-closed content protection for Skydive's own overlay windows.
//
// Electron's setContentProtection(true) maps to Windows display affinity
// (WDA_EXCLUDEFROMCAPTURE), which keeps overlay pixels out of WGC capture
// frames. When protection is unavailable or throws, callers must destroy or
// hide the window instead of ever showing unprotected content; this helper
// centralizes that decision so it can be unit-tested without Electron.
//
// The returned object is always { ok, reason }:
//   ok:true                     -> protection applied, the window may be shown
//   ok:false, unavailable       -> no setContentProtection function on the window
//   ok:false, failed            -> setContentProtection threw
export function applyContentProtection(
  win,
  protect = (target) => target.setContentProtection(true),
) {
  if (!win || typeof win.setContentProtection !== 'function') {
    return { ok: false, reason: 'content_protection_unavailable' };
  }
  try {
    protect(win);
    return { ok: true, reason: null };
  } catch {
    return { ok: false, reason: 'content_protection_failed' };
  }
}
