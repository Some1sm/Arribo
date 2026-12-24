/** What the page can be showing under the form. */
import type { Itinerary, LeftOut } from '../../shared/api/plan';
import type { TripState } from './follow';
import type { GuideStep } from './guide';
import type { NetworkFailure, TimeMode } from './query';
import type { Wishes } from './wishes';

/** What the last search asked for besides its ends, to say so and to look around it. */
export interface Asked extends Wishes {
  mode: TimeMode;
  /** The moment asked, in milliseconds. */
  at: number;
}

export interface Results {
  kind: 'results';
  itineraries: Itinerary[];
  /** How many of them are sure; the others go under their own heading. */
  sure: number;
  leftOut: LeftOut[];
  originName: string;
  destName: string;
  /** The connection that was selected is gone, and why if it is known. */
  lost: boolean;
  /** How the chosen trip goes. */
  trip: TripState | null;
  asked: Asked;
  /** Nobody gets there by the hour asked: these are the soonest. */
  tooLate: boolean;
  /** The trip of the link that was opened is not here. */
  notLinked: boolean;
}

export type View =
  | { kind: 'empty' }
  | { kind: 'loading' }
  | { kind: 'not_found' | 'no_routes'; serverMessage: string | null; asked?: Asked; before?: Asked }
  | NetworkFailure
  | Results;

export interface Guide {
  open: boolean;
  steps: GuideStep[];
  index: number;
  originName: string;
  destName: string;
}

/** The suggestion lists, which the sheet closes or moves. */
export interface Lists {
  close: () => void;
  reposition: () => void;
}
