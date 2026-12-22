/** A service notice keeps the lines its operator wrote. */
import { describe, expect, it } from 'vitest';
import { prepareNotices } from '../src/pages/home/chrome/disruptions';
import { noticeText } from '../src/shared/text';
import { bundled, declares } from './cssRules';

describe('notice text', () => {
  it('keeps lines, one blank one at most', () => {
    expect(noticeText('DIMARTS \n\n\n\nDE 8.00 A 15.00 \r\n  LÍNIA  3')).toBe('DIMARTS\n\nDE 8.00 A 15.00\nLÍNIA 3');
    expect(noticeText('<p>Parades&nbsp;anul&middot;lades</p><ul><li>La Rambla</li><li>Sant Joan</li></ul>Fi<br/>del tot')).toBe('Parades anul·lades\nLa Rambla\nSant Joan\nFi\ndel tot');
    expect(noticeText(null)).toBe('');
  });

  it('is found by words of two lines and shown with both', () => {
    const [notice] = prepareNotices([{ title: 'Avís', description: 'Parades anul·lades:\nLa Rambla' }]);
    expect(notice!.description).toBe('Parades anul·lades:\nLa Rambla');
    expect(notice!.searchText).toContain('anul·lades: la rambla');
  });

  it('is laid out line by line', () => {
    const css = bundled('index');
    declares(css, '.disruption-body-text', 'white-space: pre-line');
    declares(css, '.rail-alerts-list p', 'white-space: pre-line');
  });
});
