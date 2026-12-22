/** A Mataró Bus Volvo 7900 Hybrid in the service livery, with its destination sign. */
import { t } from '../../../shared/i18n/runtime';

const BODY = 'M20 12H286a22 22 0 0 1 22 22V80a8 8 0 0 1-8 8H18a8 8 0 0 1-8-8V22a10 10 0 0 1 10-10z';

export function BusIllustration() {
  return (
    <svg class="bus-illustration landing-hero-bus" viewBox="0 0 320 100" role="img" aria-label={t('index.heroBusAria')}>
      <defs><clipPath id="hero-bus-body"><path d={BODY} /></clipPath></defs>
      <ellipse cx="160" cy="96" rx="150" ry="3.5" fill="var(--bus-tyre)" opacity=".25" />
      <rect x="58" y="5" width="66" height="9" rx="3" fill="var(--bus-roof)" />
      <rect x="132" y="6" width="58" height="8" rx="3" fill="var(--bus-roof)" />
      <path d={BODY} fill="var(--bus-body)" stroke="var(--bus-outline)" stroke-width="1.5" />
      <g clip-path="url(#hero-bus-body)">
        <rect x="0" y="12" width="320" height="7" fill="var(--bus-blue)" />
        <rect x="10" y="22" width="300" height="34" fill="var(--bus-glass)" />
        <path d="M286 22h24v42h-24z" fill="var(--bus-glass)" />
        <path d="M206 88c32-1 62-10 104-30v30z" fill="var(--bus-blue)" />
        <path d="M232 88c26-2 50-9 78-22" stroke="var(--bus-body)" stroke-width="3" fill="none" />
        <path d="M10 82h200" stroke="var(--bus-blue)" stroke-width="3" />
      </g>
      <path d="M88 22v34M124 22v34M221 22v34" stroke="var(--bus-pillar)" stroke-width="3" />
      <path d="M64 27l8 11M94 27l8 11M132 27l8 11M196 27l8 11M229 27l8 11M296 30l7 10" stroke="var(--bus-glass-hi)" stroke-width="2.5" stroke-linecap="round" />
      <rect x="28" y="22" width="30" height="64" rx="2" fill="var(--bus-glass)" stroke="var(--bus-pillar)" stroke-width="2" />
      <path d="M43 23v62" stroke="var(--bus-pillar)" stroke-width="2" />
      <rect x="160" y="22" width="32" height="64" rx="2" fill="var(--bus-glass)" stroke="var(--bus-pillar)" stroke-width="2" />
      <path d="M176 23v62" stroke="var(--bus-pillar)" stroke-width="2" />
      <rect x="252" y="22" width="32" height="64" rx="2" fill="var(--bus-glass)" stroke="var(--bus-pillar)" stroke-width="2" />
      <path d="M268 23v62" stroke="var(--bus-pillar)" stroke-width="2" />
      <rect x="256" y="24.5" width="50" height="11" rx="2" fill="var(--bus-led-bg)" />
      <text x="281" y="32.8" text-anchor="middle" font-family="'JetBrains Mono', ui-monospace, monospace" font-size="7.6" font-weight="700" letter-spacing=".6" fill="var(--bus-led)">MATARÓ</text>
      <rect x="300" y="68" width="7" height="5" rx="1.5" fill="var(--bus-lamp)" />
      <rect x="11" y="66" width="4" height="8" rx="1.5" fill="var(--danger)" />
      <circle cx="90" cy="88" r="15" fill="var(--bus-arch)" />
      <circle cx="90" cy="88" r="12" fill="var(--bus-tyre)" />
      <circle cx="90" cy="88" r="6" fill="var(--bus-hub)" />
      <circle cx="226" cy="88" r="15" fill="var(--bus-arch)" />
      <circle cx="226" cy="88" r="12" fill="var(--bus-tyre)" />
      <circle cx="226" cy="88" r="6" fill="var(--bus-hub)" />
    </svg>
  );
}
