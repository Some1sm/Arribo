/** The inline icons of the shared chrome. */
import type { JSX } from '@solidjs/web';

interface IconProps {
  size?: number;
  width?: number;
  class?: string;
  hidden?: boolean;
  /** The navigation icons have the default square caps and joins. */
  square?: boolean;
  children: JSX.Element;
}

function Icon(props: IconProps) {
  return (
    <svg class={props.class} width={props.size ?? 16} height={props.size ?? 16} viewBox="0 0 24 24" fill="none" stroke="currentColor"
      stroke-width={props.width ?? 2.2} stroke-linecap={props.square ? undefined : 'round'} stroke-linejoin={props.square ? undefined : 'round'} aria-hidden={props.hidden ? 'true' : undefined}>
      {props.children}
    </svg>
  );
}

export function BusMark() {
  return (
    <Icon size={17}>
      <path d="M4.7 17.5H3.4A1.4 1.4 0 0 1 2 16.1V6.4A1.4 1.4 0 0 1 3.4 5H17.5A4.5 4.5 0 0 1 22 9.5v6.6a1.4 1.4 0 0 1-1.4 1.4h-1.3" />
      <path d="M9.3 17.5h5.4" />
      <path d="M2 11.6h20" />
      <path d="M7.5 5v6.6M12.5 5v6.6M17.6 5.2v6.4" />
      <circle cx="7" cy="17.5" r="2.3" />
      <circle cx="17" cy="17.5" r="2.3" />
    </Icon>
  );
}

export const MapIcon = () => <Icon size={14} width={2} square><polygon points="3 6 9 3 15 6 21 3 21 18 15 21 9 18 3 21" /></Icon>;
export const CompassIcon = () => (
  <Icon size={14} width={2} square><circle cx="12" cy="12" r="10" /><polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76" /></Icon>
);
export const ChartIcon = () => <Icon size={14} width={2} square><path d="M3 3v18h18" /><path d="m19 9-5 5-4-4-3 3" /></Icon>;

export const BarsIcon = () => <Icon size={14} width={2} square><line x1="18" y1="20" x2="18" y2="10" /><line x1="12" y1="20" x2="12" y2="4" /><line x1="6" y1="20" x2="6" y2="14" /></Icon>;

export const GearIcon = () => (
  <Icon width={2.1} hidden>
    <circle cx="12" cy="12" r="3" />
    <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
  </Icon>
);

export const SunIcon = () => (
  <Icon class="theme-icon-sun">
    <circle cx="12" cy="12" r="5" />
    <line x1="12" y1="1" x2="12" y2="3" /><line x1="12" y1="21" x2="12" y2="23" />
    <line x1="4.22" y1="4.22" x2="5.64" y2="5.64" /><line x1="18.36" y1="18.36" x2="19.78" y2="19.78" />
    <line x1="1" y1="12" x2="3" y2="12" /><line x1="21" y1="12" x2="23" y2="12" />
    <line x1="4.22" y1="19.78" x2="5.64" y2="18.36" /><line x1="18.36" y1="5.64" x2="19.78" y2="4.22" />
  </Icon>
);
export const MoonIcon = () => <Icon class="theme-icon-moon"><path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z" /></Icon>;
export const MotionOnIcon = () => (
  <Icon class="motion-icon-on" hidden><circle cx="15" cy="12" r="5" /><path d="M5 8a6 6 0 0 0 0 8" /><path d="M9 9.5a3.5 3.5 0 0 0 0 5" /></Icon>
);
export const MotionOffIcon = () => (
  <Icon class="motion-icon-off" hidden><circle cx="12" cy="12" r="9" /><line x1="10" y1="9" x2="10" y2="15" /><line x1="14" y1="9" x2="14" y2="15" /></Icon>
);
