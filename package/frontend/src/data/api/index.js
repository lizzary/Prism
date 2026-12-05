import { groupPage as group } from './gallery.js';
import { fileOperations, upload } from './files.js';
import { reindex } from './indexing.js';
import { download } from './transfers.js';
import * as arrange from '../domain/arrange.js';
import * as ordering from '../domain/colorOrder.js';
import { coverEdits, MAX_COVERS } from '../domain/covers.js';

export { events } from './realtime.js';
export { FILE_KINDS } from '../domain/files.js';
export { library, homeView, media } from './gallery.js';
export { access, settings, folders, startAccess, mcpRemote as mcp } from './access.js';
export { search, tags } from './search.js';
export { stats } from './stats.js';
export { tasks, exporter } from './transfers.js';
export { models, indexing, reminders } from './indexing.js';
export { gpu } from './gpu.js';
export { backup } from './backup.js';

export const files = { ...fileOperations, reindex, download };
export const groupPage = { ...group, upload };
export const browsing = arrange;
export const colorOrder = ordering;
export const covers = { ...coverEdits, MAX: MAX_COVERS };
