import { installWorker, type BuildInfo, type WorkerScope } from './worker';

const scope = self as unknown as WorkerScope & { __ARRIBO_BUILD__: BuildInfo };
installWorker(scope, scope.__ARRIBO_BUILD__);
