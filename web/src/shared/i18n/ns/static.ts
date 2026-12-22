import ca from '../dict/static/ca';
import { defineNamespace } from '../runtime';

export const staticNs = defineNamespace('static', ca, {
  es: () => import('../dict/static/es'),
  en: () => import('../dict/static/en'),
});
