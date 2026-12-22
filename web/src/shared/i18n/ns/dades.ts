import ca from '../dict/dades/ca';
import { defineNamespace } from '../runtime';

export const dadesNs = defineNamespace('dades', ca, {
  es: () => import('../dict/dades/es'),
  en: () => import('../dict/dades/en'),
});
