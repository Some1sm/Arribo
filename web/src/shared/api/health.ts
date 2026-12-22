/** GET /api/health (the parts the pages read). */

export interface ScheduleSeason {
  season?: 'summer' | 'winter' | string;
  seasonKnown?: boolean;
  seasonSource?: string;
}

export interface HealthResponse {
  status?: string;
  schedule?: ScheduleSeason;
}
