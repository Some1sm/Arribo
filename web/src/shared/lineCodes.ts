/**
 * Lines whose code changed, so that a saved favourite or a shared link with the old one still
 * opens the line. The server holds the same table (app/linecodes.go): add to both.
 */
export const RENAMED_LINES: Readonly<Record<string, string>> = {
  // Tordera's and Torredembarra's codes were the other way round.
  'atm_urban:TDB-U1': 'atm_urban:TRD-U1',
  'atm_urban:TDB-U2': 'atm_urban:TRD-U2',
  'atm_urban:TDB-U3': 'atm_urban:TRD-U3',
  'atm_urban:TDB-Citybus': 'atm_urban:TRD-Citybus',
  'atm_urban:TDB-Línia 3 Temporal': 'atm_urban:TRD-Línia 3 Temporal',
  'atm_urban:TRD-L1': 'atm_urban:TDB-L1',
  'atm_urban:TRD-L2': 'atm_urban:TDB-L2',
};

const byLower = new Map(Object.entries(RENAMED_LINES).map(([old, now]) => [old.toLowerCase(), now]));

/** The reference the line has now, or undefined when it did not change. */
export const renamedLine = (ref: string): string | undefined => byLower.get(ref.trim().toLowerCase());

function decoded(text: string): string {
  try {
    return decodeURIComponent(text);
  } catch {
    return text;
  }
}

/** A home page hash (`#latm_urban:TDB-U1?stop=1`) with its line's present code, or null. */
export function renamedHash(hash: string): string | null {
  const [, prefix = '', name = '', rest = ''] = /^(#(?:l(?=[a-z_]+:)|line-|linia-)?)([^?&]*)(.*)$/i.exec(hash) ?? [];
  const now = renamedLine(decoded(name));
  return now ? prefix + encodeURI(now) + rest : null;
}
