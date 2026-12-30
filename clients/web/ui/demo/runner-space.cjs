'use strict';

const { statfsSync } = require('node:fs');
const path = require('node:path');

const MiB = 1024 * 1024;
const minimum = 2048;
const warning = 4096;

// The workspace, command files and runner diagnostics can be separate mounts.
function checkSpace(env, statfs = statfsSync, log = console.log) {
  const temp = env.RUNNER_TEMP;
  const paths = {
    workspace: env.GITHUB_WORKSPACE,
    temp,
    diagnostics: env.NERV_RUNNER_DIAG_DIR || (temp && path.resolve(temp, '../../_diag')),
  };
  let ok = true;
  for (const [name, directory] of Object.entries(paths)) {
    let available;
    try {
      if (!directory || !path.isAbsolute(directory)) throw new Error();
      const { bavail, bsize } = statfs(directory);
      available = Math.floor(bavail * bsize / MiB);
      if (!Number.isFinite(available)) throw new Error();
    } catch {
      log('::error::Cannot measure ' + name + ' volume. Check runner paths and permissions (docs/OPERATIONS.md §9).');
      ok = false;
      continue;
    }
    const level = available < minimum ? '::error::' : available < warning ? '::warning::' : '';
    log(level + name + ': available=' + available + ' MiB, minimum=' + minimum + ' MiB, warning=' + warning + ' MiB');
    if (available < minimum) ok = false;
  }
  if (!ok) log('::error::Stop this run. Preserve logs and ask the runner operator to verify capacity before retrying. See docs/OPERATIONS.md §9.');
  return ok;
}

module.exports = { checkSpace };
if (require.main === module && !checkSpace(process.env)) process.exitCode = 1;
