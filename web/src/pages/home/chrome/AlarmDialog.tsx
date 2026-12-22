/** `#alarm-alert-backdrop`: the stop of the proximity alarm is near. */
import { t } from '../../../shared/i18n/runtime';
import { Dialog } from '../../../shared/ui/Dialog';
import { dismissAlarm, ringingAlarm } from '../state/alarm';

export function AlarmDialog() {
  let button!: HTMLButtonElement;
  return (
    <Dialog open={ringingAlarm() !== null} onClose={dismissAlarm} role="alertdialog" class="modal-backdrop alarm-alert-backdrop" id="alarm-alert-backdrop"
      aria-labelledby="alarm-alert-title alarm-alert-stop-name" initialFocus={() => button}>
      <div class="alarm-alert-card">
        <div class="alarm-bell-pulse">⏰</div>
        <h2 class="alarm-alert-title" id="alarm-alert-title">{t('alarm.title')}</h2>
        <p class="alarm-alert-desc" id="alarm-alert-stop-name">{ringingAlarm() ?? t('alarm.destFallback')}</p>
        <div class="alarm-alert-sub" id="alarm-alert-subtext">{t('alarm.subtext')}</div>
        <button ref={button} type="button" class="btn-primary btn-alarm-dismiss" id="btn-alarm-dismiss" onClick={dismissAlarm}>
          <span>{t('alarm.dismiss')}</span>
        </button>
      </div>
    </Dialog>
  );
}
