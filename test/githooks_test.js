'use strict';

const assert = require('node:assert/strict');
const { spawnSync } = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const ROOT = path.resolve(__dirname, '..');
const HOOK_SRC = path.join(ROOT, '.githooks', 'pre-commit');
const PKG = JSON.parse(fs.readFileSync(path.join(ROOT, 'package.json'), 'utf8'));
const { DOCS_FILES } = require('../scripts/docs_check.js');

function run(cmd, args, opts = {}) {
  return spawnSync(cmd, args, { encoding: 'utf8', ...opts });
}

function hasCommand(name) {
  return run(name, ['--version']).status === 0;
}

function copyFile(src, dest) {
  fs.mkdirSync(path.dirname(dest), { recursive: true });
  fs.copyFileSync(src, dest);
}

function writeFile(dest, content) {
  fs.mkdirSync(path.dirname(dest), { recursive: true });
  fs.writeFileSync(dest, content, 'utf8');
}

function createTempRepo() {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-githooks-'));
  const init = run('git', ['init'], { cwd: dir });
  assert.equal(init.status, 0, `git init failed: ${init.stderr}`);
  run('git', ['config', 'user.email', 'test@example.com'], { cwd: dir });
  run('git', ['config', 'user.name', 'Test User'], { cwd: dir });

  copyFile(HOOK_SRC, path.join(dir, '.githooks', 'pre-commit'));
  fs.chmodSync(path.join(dir, '.githooks', 'pre-commit'), 0o755);
  copyFile(path.join(ROOT, 'package.json'), path.join(dir, 'package.json'));
  copyFile(path.join(ROOT, 'eslint.config.js'), path.join(dir, 'eslint.config.js'));
  copyFile(path.join(ROOT, 'test', 'syntax_check.js'), path.join(dir, 'test', 'syntax_check.js'));
  copyFile(path.join(ROOT, 'scripts', 'docs_check.js'), path.join(dir, 'scripts', 'docs_check.js'));

  const nodeModulesSrc = path.join(ROOT, 'node_modules');
  if (fs.existsSync(nodeModulesSrc)) {
    fs.symlinkSync(nodeModulesSrc, path.join(dir, 'node_modules'), 'dir');
  }

  for (const doc of DOCS_FILES) {
    writeFile(path.join(dir, doc), `# ${doc}\n`);
  }

  run('git', ['add', '.'], { cwd: dir });
  const initialCommit = run('git', ['commit', '-m', 'init', '--no-verify'], { cwd: dir });
  assert.equal(initialCommit.status, 0, `initial commit failed: ${initialCommit.stderr}`);
  return dir;
}

function createMinimalBinDir(commands) {
  const binDir = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-bin-'));
  for (const name of commands) {
    const which = run('sh', ['-c', `command -v ${name}`]);
    if (which.status === 0) {
      const target = which.stdout.trim();
      if (target && fs.existsSync(target)) {
        fs.symlinkSync(target, path.join(binDir, name));
      }
    }
  }
  return binDir;
}

// 1. Static assertions (always run, including inside git-less CI containers).
{
  assert.ok(fs.existsSync(HOOK_SRC), '.githooks/pre-commit must exist');
  const hookText = fs.readFileSync(HOOK_SRC, 'utf8');
  assert.ok(hookText.startsWith('#!/bin/sh\n'), '.githooks/pre-commit must start with #!/bin/sh');
  assert.ok(hookText.includes('set -eu'), '.githooks/pre-commit must enable set -eu');
  assert.ok(!hookText.includes('\r'), '.githooks/pre-commit must use LF line endings');
  if (process.platform !== 'win32') {
    const mode = fs.statSync(HOOK_SRC).mode;
    assert.ok((mode & 0o111) !== 0, '.githooks/pre-commit must be executable');
  }

  const gitattributes = fs.readFileSync(path.join(ROOT, '.gitattributes'), 'utf8');
  assert.ok(
    gitattributes.includes('.githooks/* text eol=lf'),
    '.gitattributes must enforce LF line endings for .githooks/*'
  );

  assert.equal(typeof PKG.scripts.prepare, 'string', 'package.json must define a prepare script');

  assert.ok(Array.isArray(DOCS_FILES) && DOCS_FILES.length > 0, 'scripts/docs_check.js must export non-empty DOCS_FILES');
  const docsCaseMatch = hookText.match(/case "\$f" in\s*\n\s*([^\n]+)\)\s*\n\s*need_docs=1/);
  assert.ok(docsCaseMatch, '.githooks/pre-commit must contain a case arm setting need_docs=1');
  const hookDocsPatterns = new Set(docsCaseMatch[1].split('|').map((p) => p.trim()));
  for (const doc of DOCS_FILES) {
    assert.ok(
      hookDocsPatterns.has(doc),
      `.githooks/pre-commit need_docs trigger must include ${doc} from scripts/docs_check.js`
    );
  }

  // Running prepare outside a git worktree must exit 0.
  const nonGitDir = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-nogit-'));
  try {
    const res = run('sh', ['-c', PKG.scripts.prepare], { cwd: nonGitDir });
    assert.equal(res.status, 0, `prepare outside git repo should exit 0, got ${res.status}: ${res.stderr}`);
  } finally {
    fs.rmSync(nonGitDir, { recursive: true, force: true });
  }

  // Running prepare when git is absent from PATH must exit 0.
  const nodeOnlyPath = path.dirname(process.execPath);
  const resNoGit = run(process.execPath, ['-e', PKG.scripts.prepare.replace(/^node -e "/, '').replace(/"$/, '').replace(/\\"/g, '"')], {
    cwd: ROOT,
    env: { ...process.env, PATH: nodeOnlyPath }
  });
  assert.equal(resNoGit.status, 0, `prepare without git on PATH should exit 0, got ${resNoGit.status}: ${resNoGit.stderr}`);
}

// 2. End-to-end Git hook tests (run when git is available).
if (!hasCommand('git')) {
  console.log('githooks_test: git not installed; static and git-less prepare checks passed.');
  process.exit(0);
}

const repoDir = createTempRepo();
const cleanupDirs = [repoDir];

try {
  // 2a. prepare sets core.hooksPath to .githooks inside a git worktree.
  {
    const res = run('sh', ['-c', PKG.scripts.prepare], { cwd: repoDir });
    assert.equal(res.status, 0, `prepare inside git repo failed: ${res.stderr}`);
    const hooksPath = run('git', ['config', '--get', 'core.hooksPath'], { cwd: repoDir });
    assert.equal(hooksPath.status, 0);
    assert.equal(hooksPath.stdout.trim(), '.githooks');
  }

  // 2b. Unformatted Go file fails with file path and gofmt -w hint; formatted passes.
  if (hasCommand('gofmt')) {
    writeFile(path.join(repoDir, 'app', 'sample.go'), 'package main\nfunc main(){println("hi")}\n');
    run('git', ['add', 'app/sample.go'], { cwd: repoDir });
    const badGo = run('git', ['commit', '-m', 'unformatted go'], { cwd: repoDir });
    assert.notEqual(badGo.status, 0, 'unformatted Go file should block commit');
    const out = badGo.stdout + badGo.stderr;
    assert.ok(out.includes('app/sample.go'), `expected app/sample.go in output: ${out}`);
    assert.ok(out.includes('gofmt -w'), `expected gofmt -w hint in output: ${out}`);

    writeFile(path.join(repoDir, 'app', 'sample.go'), 'package main\n\nfunc main() { println("hi") }\n');
    run('git', ['add', 'app/sample.go'], { cwd: repoDir });
    const goodGo = run('git', ['commit', '-m', 'formatted go'], { cwd: repoDir });
    assert.equal(goodGo.status, 0, `formatted Go file should pass: ${goodGo.stdout}${goodGo.stderr}`);
  }

  // 2c. Docker fallback when host gofmt is absent.
  {
    const fakeBin = createMinimalBinDir(['git', 'sh', 'printf', 'env']);
    cleanupDirs.push(fakeBin);
    const dockerLog = path.join(fakeBin, 'docker.log');
    const fakeDocker = path.join(fakeBin, 'docker');
    writeFile(
      fakeDocker,
      [
        '#!/bin/sh',
        `printf '%s\\n' "$*" >> "${dockerLog}"`,
        'if [ "${FAKE_GOFMT_UNFORMATTED:-0}" = "1" ]; then',
        '  echo "app/docker_test.go"',
        'fi',
        'exit 0'
      ].join('\n') + '\n'
    );
    fs.chmodSync(fakeDocker, 0o755);

    writeFile(path.join(repoDir, 'app', 'docker_test.go'), 'package main\n');
    run('git', ['add', 'app/docker_test.go'], { cwd: repoDir });

    const failDocker = run('git', ['commit', '-m', 'docker gofmt fail'], {
      cwd: repoDir,
      env: { ...process.env, PATH: fakeBin, FAKE_GOFMT_UNFORMATTED: '1' }
    });
    assert.notEqual(failDocker.status, 0, 'docker fallback should block unformatted Go');
    assert.ok(
      (failDocker.stdout + failDocker.stderr).includes('app/docker_test.go'),
      'docker fallback should print unformatted file path'
    );
    const logged = fs.readFileSync(dockerLog, 'utf8');
    assert.ok(logged.includes('golang:1.26-alpine gofmt -l app/docker_test.go'), `unexpected docker args: ${logged}`);

    const passDocker = run('git', ['commit', '-m', 'docker gofmt pass'], {
      cwd: repoDir,
      env: { ...process.env, PATH: fakeBin, FAKE_GOFMT_UNFORMATTED: '0' }
    });
    assert.equal(passDocker.status, 0, `docker fallback should pass formatted Go: ${passDocker.stdout}${passDocker.stderr}`);
  }

  // 2d. Missing both host tool and docker exits non-zero with explicit error.
  {
    const noToolsBin = createMinimalBinDir(['git', 'sh', 'printf']);
    cleanupDirs.push(noToolsBin);

    writeFile(path.join(repoDir, 'app', 'missing_tool.go'), 'package main\n');
    run('git', ['add', 'app/missing_tool.go'], { cwd: repoDir });
    const noGo = run('git', ['commit', '-m', 'no go toolchain'], {
      cwd: repoDir,
      env: { ...process.env, PATH: noToolsBin }
    });
    assert.notEqual(noGo.status, 0, 'missing gofmt and docker must fail');
    assert.ok(
      (noGo.stdout + noGo.stderr).includes("neither 'gofmt' nor 'docker'"),
      `expected missing gofmt/docker error: ${noGo.stderr}`
    );
    run('git', ['reset', 'HEAD', '--', 'app/missing_tool.go'], { cwd: repoDir });
    fs.rmSync(path.join(repoDir, 'app', 'missing_tool.go'));

    writeFile(path.join(repoDir, 'README.md'), '# Updated\n');
    run('git', ['add', 'README.md'], { cwd: repoDir });
    const noNode = run('git', ['commit', '-m', 'no node toolchain'], {
      cwd: repoDir,
      env: { ...process.env, PATH: noToolsBin }
    });
    assert.notEqual(noNode.status, 0, 'missing node and docker must fail');
    assert.ok(
      (noNode.stdout + noNode.stderr).includes("neither 'node' nor 'docker'"),
      `expected missing node/docker error: ${noNode.stderr}`
    );
    run('git', ['reset', 'HEAD', '--', 'README.md'], { cwd: repoDir });
    run('git', ['checkout', '--', 'README.md'], { cwd: repoDir });
  }

  // 2e. JS syntax error fails.
  {
    writeFile(path.join(repoDir, 'public', 'js', 'bad_syntax.js'), 'function broken( {\n');
    run('git', ['add', 'public/js/bad_syntax.js'], { cwd: repoDir });
    const badSyntax = run('git', ['commit', '-m', 'js syntax error'], { cwd: repoDir });
    assert.notEqual(badSyntax.status, 0, 'JS syntax error should block commit');
    assert.ok(
      (badSyntax.stdout + badSyntax.stderr).includes('Syntax Error'),
      `expected syntax error output: ${badSyntax.stdout}${badSyntax.stderr}`
    );
    run('git', ['reset', 'HEAD', '--', 'public/js/bad_syntax.js'], { cwd: repoDir });
    fs.rmSync(path.join(repoDir, 'public', 'js', 'bad_syntax.js'));
  }

  // 2f. JS/CJS ESLint errors and warnings fail; valid JS and CJS pass.
  {
    writeFile(path.join(repoDir, 'public', 'js', 'bad_lint.js'), 'const x = 1;\nx = 2;\n');
    run('git', ['add', 'public/js/bad_lint.js'], { cwd: repoDir });
    const badLint = run('git', ['commit', '-m', 'js eslint error'], { cwd: repoDir });
    assert.notEqual(badLint.status, 0, 'JS ESLint error should block commit');
    assert.ok(
      (badLint.stdout + badLint.stderr).includes('no-const-assign'),
      `expected no-const-assign in output: ${badLint.stdout}${badLint.stderr}`
    );
    run('git', ['reset', 'HEAD', '--', 'public/js/bad_lint.js'], { cwd: repoDir });
    fs.rmSync(path.join(repoDir, 'public', 'js', 'bad_lint.js'));

    writeFile(path.join(repoDir, 'test', 'warn_lint.js'), 'const unusedVar = 1;\n');
    run('git', ['add', 'test/warn_lint.js'], { cwd: repoDir });
    const warnLint = run('git', ['commit', '-m', 'js eslint warning'], { cwd: repoDir });
    assert.notEqual(warnLint.status, 0, 'JS ESLint warning should block commit (--max-warnings 0)');
    assert.ok(
      (warnLint.stdout + warnLint.stderr).includes('no-unused-vars'),
      `expected no-unused-vars in output: ${warnLint.stdout}${warnLint.stderr}`
    );
    run('git', ['reset', 'HEAD', '--', 'test/warn_lint.js'], { cwd: repoDir });
    fs.rmSync(path.join(repoDir, 'test', 'warn_lint.js'));

    writeFile(path.join(repoDir, 'public', 'js', 'good.js'), 'window.arriboHookTest = 1;\n');
    run('git', ['add', 'public/js/good.js'], { cwd: repoDir });
    const goodJs = run('git', ['commit', '-m', 'valid js'], { cwd: repoDir });
    assert.equal(goodJs.status, 0, `valid JS should pass: ${goodJs.stdout}${goodJs.stderr}`);

    writeFile(path.join(repoDir, 'test', 'helpers', 'bad_helper.cjs'), 'module.exports = missingSymbol;\n');
    run('git', ['add', 'test/helpers/bad_helper.cjs'], { cwd: repoDir });
    const badCjs = run('git', ['commit', '-m', 'cjs eslint error'], { cwd: repoDir });
    assert.notEqual(badCjs.status, 0, 'CJS ESLint error should block commit even without staged .js files');
    assert.ok(
      (badCjs.stdout + badCjs.stderr).includes('no-undef'),
      `expected no-undef in output: ${badCjs.stdout}${badCjs.stderr}`
    );
    run('git', ['reset', 'HEAD', '--', 'test/helpers/bad_helper.cjs'], { cwd: repoDir });
    fs.rmSync(path.join(repoDir, 'test', 'helpers', 'bad_helper.cjs'));

    writeFile(path.join(repoDir, 'test', 'helpers', 'good_helper.cjs'), 'module.exports = { ok: true };\n');
    run('git', ['add', 'test/helpers/good_helper.cjs'], { cwd: repoDir });
    const goodCjs = run('git', ['commit', '-m', 'valid cjs'], { cwd: repoDir });
    assert.equal(goodCjs.status, 0, `valid CJS helper should pass: ${goodCjs.stdout}${goodCjs.stderr}`);

    const origEslintConfig = fs.readFileSync(path.join(repoDir, 'eslint.config.js'), 'utf8');
    writeFile(
      path.join(repoDir, 'eslint.config.js'),
      origEslintConfig + '\nfunction _lintCheck() { return missingConfigRef; }\n'
    );
    run('git', ['add', 'eslint.config.js'], { cwd: repoDir });
    const badConfig = run('git', ['commit', '-m', 'eslint config defect'], { cwd: repoDir });
    assert.notEqual(badConfig.status, 0, 'lint defect in eslint.config.js should block commit');
    assert.ok(
      (badConfig.stdout + badConfig.stderr).includes('no-undef'),
      `expected no-undef in eslint.config.js output: ${badConfig.stdout}${badConfig.stderr}`
    );
    run('git', ['reset', 'HEAD', '--', 'eslint.config.js'], { cwd: repoDir });
    run('git', ['checkout', '--', 'eslint.config.js'], { cwd: repoDir });
  }

  // 2g. Broken relative link in every DOCS_FILES entry fails with docs_check.js output; valid link passes.
  {
    for (const doc of DOCS_FILES) {
      writeFile(path.join(repoDir, doc), `# ${doc}\nSee [missing](does_not_exist.md).\n`);
      run('git', ['add', doc], { cwd: repoDir });
      const badDocs = run('git', ['commit', '-m', `broken docs link in ${doc}`], { cwd: repoDir });
      assert.notEqual(badDocs.status, 0, `broken link in ${doc} should block commit`);
      assert.ok(
        (badDocs.stdout + badDocs.stderr).includes('Missing link: does_not_exist.md'),
        `expected docs_check output for ${doc}: ${badDocs.stdout}${badDocs.stderr}`
      );

      const validTarget = doc === 'README.md' ? 'AGENTS.md' : path.posix.relative(path.posix.dirname(doc), 'README.md');
      writeFile(path.join(repoDir, doc), `# ${doc}\nSee [valid](${validTarget}).\n`);
      run('git', ['add', doc], { cwd: repoDir });
      const goodDocs = run('git', ['commit', '-m', `valid docs link in ${doc}`], { cwd: repoDir });
      assert.equal(goodDocs.status, 0, `valid ${doc} should pass: ${goodDocs.stdout}${goodDocs.stderr}`);
    }

    // Deleting or renaming a linked non-script file blocks commit until links are updated.
    writeFile(path.join(repoDir, 'linked_note.md'), '# Linked Note\n');
    writeFile(path.join(repoDir, 'UI_GUIDE.md'), '# UI_GUIDE.md\nSee [note](linked_note.md).\n');
    run('git', ['add', 'linked_note.md', 'UI_GUIDE.md'], { cwd: repoDir });
    const addLinked = run('git', ['commit', '-m', 'add linked note'], { cwd: repoDir });
    assert.equal(addLinked.status, 0, `adding linked note should pass: ${addLinked.stdout}${addLinked.stderr}`);

    run('git', ['rm', 'linked_note.md'], { cwd: repoDir });
    const deleteLinked = run('git', ['commit', '-m', 'delete linked note'], { cwd: repoDir });
    assert.notEqual(deleteLinked.status, 0, 'deleting a linked file should block commit');
    assert.ok(
      (deleteLinked.stdout + deleteLinked.stderr).includes('Missing link: linked_note.md'),
      `expected docs_check output on deletion: ${deleteLinked.stdout}${deleteLinked.stderr}`
    );
    run('git', ['reset', 'HEAD', '--', 'linked_note.md'], { cwd: repoDir });
    run('git', ['checkout', '--', 'linked_note.md'], { cwd: repoDir });

    run('git', ['mv', 'linked_note.md', 'renamed_note.md'], { cwd: repoDir });
    const renameLinked = run('git', ['commit', '-m', 'rename linked note'], { cwd: repoDir });
    assert.notEqual(renameLinked.status, 0, 'renaming a linked file without updating doc link should block commit');
    assert.ok(
      (renameLinked.stdout + renameLinked.stderr).includes('Missing link: linked_note.md'),
      `expected docs_check output on rename: ${renameLinked.stdout}${renameLinked.stderr}`
    );

    writeFile(path.join(repoDir, 'UI_GUIDE.md'), '# UI_GUIDE.md\nSee [note](renamed_note.md).\n');
    run('git', ['add', 'UI_GUIDE.md'], { cwd: repoDir });
    const renameFixed = run('git', ['commit', '-m', 'rename linked note and update link'], { cwd: repoDir });
    assert.equal(renameFixed.status, 0, `rename with updated link should pass: ${renameFixed.stdout}${renameFixed.stderr}`);
  }

  // 2h. Expanded docs triggers: UI_GUIDE.md, app/README.md, and deleted public/* files trigger docs_check.js.
  {
    writeFile(path.join(repoDir, 'UI_GUIDE.md'), '# UI Guide\n```css\nbody { color: red; }\n');
    run('git', ['add', 'UI_GUIDE.md'], { cwd: repoDir });
    const badUiGuide = run('git', ['commit', '-m', 'unclosed fence in UI_GUIDE.md'], { cwd: repoDir });
    assert.notEqual(badUiGuide.status, 0, 'unclosed fence in UI_GUIDE.md should trigger docs_check and block commit');
    assert.ok(
      (badUiGuide.stdout + badUiGuide.stderr).includes('Unclosed code fence'),
      `expected unclosed code fence output: ${badUiGuide.stdout}${badUiGuide.stderr}`
    );
    writeFile(path.join(repoDir, 'UI_GUIDE.md'), '# UI Guide\n```css\nbody { color: red; }\n```\n');
    run('git', ['add', 'UI_GUIDE.md'], { cwd: repoDir });
    const goodUiGuide = run('git', ['commit', '-m', 'valid UI_GUIDE.md'], { cwd: repoDir });
    assert.equal(goodUiGuide.status, 0, `valid UI_GUIDE.md should pass: ${goodUiGuide.stdout}${goodUiGuide.stderr}`);

    writeFile(path.join(repoDir, 'app', 'README.md'), '# App\nMissing `public/js/missing_app_ref.js`.\n');
    run('git', ['add', 'app/README.md'], { cwd: repoDir });
    const badAppReadme = run('git', ['commit', '-m', 'broken path in app/README.md'], { cwd: repoDir });
    assert.notEqual(badAppReadme.status, 0, 'broken backticked path in app/README.md should block commit');
    assert.ok(
      (badAppReadme.stdout + badAppReadme.stderr).includes('Missing backticked path'),
      `expected missing backticked path output: ${badAppReadme.stdout}${badAppReadme.stderr}`
    );
    writeFile(path.join(repoDir, 'app', 'README.md'), '# App\n');
    run('git', ['add', 'app/README.md'], { cwd: repoDir });
    const goodAppReadme = run('git', ['commit', '-m', 'valid app/README.md'], { cwd: repoDir });
    assert.equal(goodAppReadme.status, 0, `valid app/README.md should pass: ${goodAppReadme.stdout}${goodAppReadme.stderr}`);

    // Deleting a public/* file referenced in README.md must trigger docs_check.js and block commit.
    writeFile(path.join(repoDir, 'public', 'js', 'ephemeral.js'), 'window.__ephemeral = 1;\n');
    writeFile(path.join(repoDir, 'README.md'), '# README\nUses `public/js/ephemeral.js`.\n');
    run('git', ['add', 'public/js/ephemeral.js', 'README.md'], { cwd: repoDir });
    const addPublic = run('git', ['commit', '-m', 'add public file referenced in README'], { cwd: repoDir });
    assert.equal(addPublic.status, 0, `adding referenced public file should pass: ${addPublic.stdout}${addPublic.stderr}`);

    run('git', ['rm', 'public/js/ephemeral.js'], { cwd: repoDir });
    const delPublic = run('git', ['commit', '-m', 'delete referenced public file'], { cwd: repoDir });
    assert.notEqual(delPublic.status, 0, 'deleting referenced public/* file should trigger docs_check and block commit');
    assert.ok(
      (delPublic.stdout + delPublic.stderr).includes('public/js/ephemeral.js'),
      `expected missing backticked path for deleted public file: ${delPublic.stdout}${delPublic.stderr}`
    );
    run('git', ['reset', 'HEAD', '--', 'public/js/ephemeral.js'], { cwd: repoDir });
    run('git', ['checkout', '--', 'public/js/ephemeral.js'], { cwd: repoDir });
  }

  // 2h. Staged edits to UI_GUIDE.md, app/README.md, and public/* trigger docs_check.js
  // and verify backticked public/js/... and public/css/... paths exist on disk.
  {
    writeFile(path.join(repoDir, 'UI_GUIDE.md'), '# UI_GUIDE\nSee `public/css/missing-sheet.css`.\n');
    run('git', ['add', 'UI_GUIDE.md'], { cwd: repoDir });
    const badUiGuide = run('git', ['commit', '-m', 'broken css path in UI_GUIDE'], { cwd: repoDir });
    assert.notEqual(badUiGuide.status, 0, 'broken backticked CSS path in UI_GUIDE.md should block commit');
    assert.ok(
      /Missing (?:frontend|backticked) path.*public\/css\/missing-sheet\.css/.test(badUiGuide.stdout + badUiGuide.stderr),
      `expected missing frontend path error: ${badUiGuide.stdout}${badUiGuide.stderr}`
    );

    writeFile(path.join(repoDir, 'public', 'css', 'present.css'), 'body { margin: 0; }\n');
    writeFile(path.join(repoDir, 'UI_GUIDE.md'), '# UI_GUIDE\nSee `public/css/present.css`.\n');
    run('git', ['add', 'UI_GUIDE.md', 'public/css/present.css'], { cwd: repoDir });
    const goodUiGuide = run('git', ['commit', '-m', 'valid css path in UI_GUIDE'], { cwd: repoDir });
    assert.equal(goodUiGuide.status, 0, `valid UI_GUIDE.md should pass: ${goodUiGuide.stdout}${goodUiGuide.stderr}`);

    writeFile(path.join(repoDir, 'app', 'README.md'), '# app/README\nSee `public/js/missing-script.js`.\n');
    run('git', ['add', 'app/README.md'], { cwd: repoDir });
    const badAppReadme = run('git', ['commit', '-m', 'broken js path in app/README'], { cwd: repoDir });
    assert.notEqual(badAppReadme.status, 0, 'broken backticked JS path in app/README.md should block commit');
    assert.ok(
      /Missing (?:frontend|backticked) path.*public\/js\/missing-script\.js/.test(badAppReadme.stdout + badAppReadme.stderr),
      `expected missing frontend path error: ${badAppReadme.stdout}${badAppReadme.stderr}`
    );

    writeFile(path.join(repoDir, 'app', 'README.md'), '# app/README\nSee `public/js/good.js`.\n');
    run('git', ['add', 'app/README.md'], { cwd: repoDir });
    const goodAppReadme = run('git', ['commit', '-m', 'valid js path in app/README'], { cwd: repoDir });
    assert.equal(goodAppReadme.status, 0, `valid app/README.md should pass: ${goodAppReadme.stdout}${goodAppReadme.stderr}`);

    // Deleting a documented public/* file triggers docs_check.js and blocks commit.
    run('git', ['rm', 'public/css/present.css'], { cwd: repoDir });
    const delPublic = run('git', ['commit', '-m', 'delete documented css'], { cwd: repoDir });
    assert.notEqual(delPublic.status, 0, 'deleting a documented public/* file should trigger docs_check and block commit');
    assert.ok(
      /Missing (?:frontend|backticked) path.*public\/css\/present\.css/.test(delPublic.stdout + delPublic.stderr),
      `expected missing frontend path error on delete: ${delPublic.stdout}${delPublic.stderr}`
    );
    run('git', ['reset', 'HEAD', '--', 'public/css/present.css'], { cwd: repoDir });
    run('git', ['checkout', '--', 'public/css/present.css'], { cwd: repoDir });

    // Editing a public/* file triggers docs_check.js even when no doc file is staged.
    writeFile(path.join(repoDir, 'UI_GUIDE.md'), '# UI_GUIDE\nSee `public/js/not-there.js`.\n');
    writeFile(path.join(repoDir, 'public', 'js', 'screens', 'main', 'sample.js'), '(function () { window.__s = 1; })();\n');
    run('git', ['add', 'public/js/screens/main/sample.js'], { cwd: repoDir });
    const publicEdit = run('git', ['commit', '-m', 'edit public js with broken doc'], { cwd: repoDir });
    assert.notEqual(publicEdit.status, 0, 'staging public/* edit should trigger docs_check.js');
    assert.ok(
      /Missing (?:frontend|backticked) path.*public\/js\/not-there\.js/.test(publicEdit.stdout + publicEdit.stderr),
      `expected docs_check failure on public/* edit: ${publicEdit.stdout}${publicEdit.stderr}`
    );
    run('git', ['reset', 'HEAD', '--', 'public/js/screens/main/sample.js'], { cwd: repoDir });
    fs.rmSync(path.join(repoDir, 'public/js/screens/main/sample.js'));
    run('git', ['checkout', '--', 'UI_GUIDE.md'], { cwd: repoDir });
  }

  console.log('githooks_test: all checks passed.');
} finally {
  for (const d of cleanupDirs) {
    fs.rmSync(d, { recursive: true, force: true });
  }
}
