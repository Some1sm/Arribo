import ca from '../dict/common/ca';
import { defineNamespace } from '../runtime';

export const commonNs = defineNamespace('common', ca, {
  es: () => import('../dict/common/es'),
  en: () => import('../dict/common/en'),
});
