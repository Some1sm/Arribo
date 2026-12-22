/** The attributes of a button that shows and hides something; spread them on the JSX button. */

export interface DisclosureOptions {
  expanded: boolean;
  expandLabel: string;
  collapseLabel: string;
  controlsId?: string;
  setTitle?: boolean;
}

export function disclosureProps(options: DisclosureOptions) {
  const expandLabel = options.expandLabel.trim();
  const collapseLabel = options.collapseLabel.trim();
  if (!expandLabel || !collapseLabel) throw new Error('disclosureProps requires non-empty expandLabel and collapseLabel');
  const label = options.expanded ? collapseLabel : expandLabel;
  return {
    'aria-expanded': options.expanded ? ('true' as const) : ('false' as const),
    'aria-label': label,
    ...(options.setTitle === false ? {} : { title: label }),
    ...(options.controlsId ? { 'aria-controls': options.controlsId } : {}),
  };
}

/** The same for a button that exists outside JSX (inside a map popup). */
export function syncDisclosureButton(button: Element, options: DisclosureOptions): boolean {
  for (const [name, value] of Object.entries(disclosureProps(options))) button.setAttribute(name, value);
  return options.expanded;
}
