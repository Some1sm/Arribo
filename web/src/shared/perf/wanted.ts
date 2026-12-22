const KEY = 'arribo_perf';

/** `?perf=1` turns the frame-rate display on for this tab, `?perf=0` turns it off again. */
export function meterWanted(search: string): boolean {
  const asked = new URLSearchParams(search).get('perf');
  try {
    if (asked === '1') sessionStorage.setItem(KEY, '1');
    else if (asked !== null) sessionStorage.removeItem(KEY);
    return sessionStorage.getItem(KEY) === '1';
  } catch {
    return asked === '1';
  }
}
