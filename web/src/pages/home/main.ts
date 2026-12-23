import 'leaflet/dist/leaflet.css';
import '../../styles/base.css';
import '../../styles/index.css';
import { mountAfterPaint } from '../../shared/ui/mountPage';
import * as page from './Page';

// In a task of its own: together with loading the code it would hold a tap up.
setTimeout(() => mountAfterPaint(page));
