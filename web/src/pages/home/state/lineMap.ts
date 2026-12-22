/** The link between the line view and its map, which loads after the first content. */
import type { LineMap } from '../../../map/types';

let map: LineMap | null = null;
let waiting: Array<(map: LineMap) => void> = [];

/** Called by the map card once the map exists. Returns the disconnect. */
export function connectLineMap(ready: LineMap): () => void {
  map = ready;
  const tasks = waiting;
  waiting = [];
  for (const task of tasks) task(ready);
  return () => { if (map === ready) map = null; };
}

/** Runs now, or as soon as the map has loaded. */
export function withLineMap(task: (map: LineMap) => void): void {
  if (map) task(map);
  else waiting.push(task);
}
