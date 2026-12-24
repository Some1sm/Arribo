import '../../styles/base.css';
import '../../styles/facts.css';
import { mountPage } from '../../shared/ui/mountPage';
import * as page from './Page';

// In a task of its own: together with loading the code it would hold a tap up.
setTimeout(() => mountPage(page));
