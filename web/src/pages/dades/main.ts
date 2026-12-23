import '../../styles/base.css';
import '../../styles/dades.css';
import { mountAfterPaint } from '../../shared/ui/mountPage';
import * as page from './Page';

// Built from many parts: the first paint does not wait for them.
// In a task of its own: together with loading the code it would hold a tap up.
setTimeout(() => mountAfterPaint(page));
