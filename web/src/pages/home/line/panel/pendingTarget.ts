/** A stop to make the target of the next line that opens (a connection picked in the stop dialog). */
let wanted: string | null = null;

export const setPendingTarget = (id: string): void => { wanted = id; };

export function takePendingTarget(): string | null {
  const id = wanted;
  wanted = null;
  return id;
}
