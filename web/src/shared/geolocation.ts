/** Whether the page may read the position. Asking opens no dialog. */
export async function geolocationPermission(): Promise<'granted' | 'prompt' | 'denied' | 'unavailable'> {
  if (!navigator.geolocation || !window.isSecureContext) return 'unavailable';
  try {
    return (await navigator.permissions.query({ name: 'geolocation' })).state;
  } catch {
    return 'prompt';
  }
}
