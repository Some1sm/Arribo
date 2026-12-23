/** What the server shows for a line that has no code in public (`noPublicCode` in app/linelabels.go). */
export const NO_CODE = 'Bus';

/** "L6: Terminal - Hospital", or only the name of a line without a code. */
export const codeAndName = (line: { code?: string; name?: string }, between = ': '): string =>
  (line.code && line.code !== NO_CODE ? [line.code, line.name] : [line.name || line.code]).filter(Boolean).join(between);
