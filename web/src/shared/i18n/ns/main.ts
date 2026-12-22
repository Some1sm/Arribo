import ca from '../dict/main/ca';
import { defineNamespace } from '../runtime';

export const mainNs = defineNamespace('main', ca, {
  es: () => import('../dict/main/es'),
  en: () => import('../dict/main/en'),
});
