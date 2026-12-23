/**
 * The planner's address for leaving from one stop. A name alone can be several stops, so the
 * stop's id and place go with it.
 */
export function planFromStop(stop: { id?: string | undefined; name?: string | undefined; lat?: number | undefined; lon?: number | undefined }): string {
  if (!stop.name) return '/plan';
  const params = new URLSearchParams({ from: stop.name });
  if (stop.id) params.set('fromStop', stop.id);
  if (stop.lat != null && stop.lon != null) {
    params.set('fromLat', String(stop.lat));
    params.set('fromLon', String(stop.lon));
  }
  return `/plan?${params}`;
}
