/** For the keyboard hint: ⌘ on Apple devices, Ctrl elsewhere. */
export function isApplePlatform(): boolean {
  const nav = navigator as Navigator & { userAgentData?: { platform?: string } };
  const platform = String(nav.userAgentData?.platform || nav.platform || nav.userAgent || '');
  return !platform || /mac|iphone|ipad|ipod/i.test(platform);
}
