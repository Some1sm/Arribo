/** Base map tiles (CARTO): the public browser key of this site. */

const CARTO_KEY = 'cb1_2e4m_1_e5f70f18572ed17fe4483c7e';

export function tileLayerUrl(theme: 'light' | 'dark'): string {
  const style = theme === 'dark' ? 'dark_all' : 'voyager';
  return `https://{s}.basemaps.cartocdn.com/rastertiles/${style}/{z}/{x}/{y}{r}.png?key=${CARTO_KEY}`;
}
