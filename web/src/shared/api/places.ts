/** Stops, places and addresses: /api/stops/nearby, /api/search/stops, /api/geocode. */

export interface NearbyLine {
  id?: string;
  code?: string;
  color?: string | null;
  textColor?: string | null;
}

export interface NearbyDeparture {
  lineId?: string;
  destination?: string;
  minutesAway?: number | null;
  departureTime?: string;
}

export interface NearbyStop {
  id: string;
  code?: string;
  name: string;
  lat?: number;
  lon?: number;
  agency?: string;
  agencyId?: string;
  mode?: string;
  lineId?: string;
  lines?: NearbyLine[];
  departures?: NearbyDeparture[];
  distanceMeters: number;
  walkingMinutes?: number;
}

export interface NearbyStopsResponse {
  success?: boolean;
  stops?: NearbyStop[];
  error?: string;
}

export interface GeocodeHit {
  type?: 'stop' | 'street' | string;
  name: string;
  subtitle?: string;
  lat: number;
  lon: number;
}

export interface GeocodeResponse {
  success?: boolean;
  results?: GeocodeHit[];
}

export const nearbyStopsUrl = (lat: number | string, lon: number | string, radius: number, limit: number, departures = true) =>
  `/api/stops/nearby?lat=${lat}&lon=${lon}&radius=${radius}&limit=${limit}${departures ? '' : '&departures=false'}`;

export const geocodeUrl = (query: string) => `/api/geocode?q=${encodeURIComponent(query)}`;
