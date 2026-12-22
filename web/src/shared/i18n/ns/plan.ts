import ca from '../dict/plan/ca';
import { defineNamespace } from '../runtime';

export const planNs = defineNamespace('plan', ca, {
  es: () => import('../dict/plan/es'),
  en: () => import('../dict/plan/en'),
});
