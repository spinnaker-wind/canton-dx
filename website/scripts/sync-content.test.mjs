// scripts/sync-content.test.mjs — hardening & behavior tests for sync-content.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, mkdirSync, writeFileSync, symlinkSync, existsSync, readFileSync, rmSync, renameSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { isSafeRel, safeResolveUnder, extractTitleAndStripH1 } from './sync-content.mjs';

// Fixture repositories are real git repositories so sources can be tracked.
const GIT_ENV = { ...process.env, GIT_CONFIG_GLOBAL: '/dev/null', GIT_CONFIG_NOSYSTEM: '1' };
delete GIT_ENV.GIT_DIR;
delete GIT_ENV.GIT_WORK_TREE;
delete GIT_ENV.GIT_INDEX_FILE;
function git(repo, args) {
  execFileSync('git', ['-C', repo, ...args], { env: GIT_ENV, stdio: ['ignore', 'pipe', 'pipe'] });
}
function gitInit(repo) {
  git(repo, ['init', '-q']);
}
// Stage everything currently in the fixture (tracked sources).
function gitTrackAll(repo) {
  git(repo, ['add', '-A', '--', '.']);
}

const SCRIPT = join(dirname(fileURLToPath(import.meta.url)), 'sync-content.mjs');

function runCli(args) {
  try {
    const stdout = execFileSync(process.execPath, [SCRIPT, ...args], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
    return { status: 0, stdout, stderr: '' };
  } catch (err) {
    return { status: err.status ?? 1, stdout: err.stdout?.toString() ?? '', stderr: err.stderr?.toString() ?? '' };
  }
}

function makeFixtureRepo(t) {
  const root = mkdtempSync(join(tmpdir(), 'cdx-sync-test-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const repo = join(root, 'repo');
  const site = join(root, 'site');
  mkdirSync(repo, { recursive: true });
  gitInit(repo);
  mkdirSync(join(repo, 'docs/internal'), { recursive: true });
  mkdirSync(join(repo, 'examples/ex1'), { recursive: true });
  mkdirSync(join(repo, 'corpus/c01'), { recursive: true });
  mkdirSync(join(site, 'src/content/docs'), { recursive: true });
  writeFileSync(join(repo, 'go.mod'), 'module github.com/spinnaker-wind/canton-dx\n\ngo 1.24\n');
  writeFileSync(join(site, 'src/content/docs/index.mdx'), '---\ntitle: Home\n---\n');
  writeFileSync(join(site, 'src/content/docs/404.mdx'), '---\ntitle: 404\n---\n');
  return { root, repo, site };
}

test('CLI refuses missing --repo or missing value', () => {
  const r1 = runCli([]);
  assert.notEqual(r1.status, 0);
  assert.match(r1.stderr, /missing required --repo/);

  const r2 = runCli(['--repo']);
  assert.notEqual(r2.status, 0);
  assert.match(r2.stderr, /--repo requires a directory path/);
});

test('CLI refuses non-git directory and non-canton-dx go.mod', (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'cdx-nongit-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));

  const r1 = runCli(['--repo', dir]);
  assert.notEqual(r1.status, 0);
  assert.match(r1.stderr, /missing a real \.git entry/);

  mkdirSync(join(dir, '.git'));
  writeFileSync(join(dir, 'go.mod'), 'module github.com/example/other-repo\n');
  const r2 = runCli(['--repo', dir]);
  assert.notEqual(r2.status, 0);
  assert.match(r2.stderr, /does not declare module github\.com\/spinnaker-wind\/canton-dx/);
});

test('refuses a .git entry that is a symbolic link', (t) => {
  const { root, repo, site } = makeFixtureRepo(t);
  writeFileSync(join(repo, 'docs/ok.md'), '# Public Guide\n');
  gitTrackAll(repo);
  const realGit = join(root, 'real-git');
  renameSync(join(repo, '.git'), realGit);
  symlinkSync(realGit, join(repo, '.git'));

  const res = runCli(['--repo', repo, '--site-root', site]);
  assert.notEqual(res.status, 0);
  assert.match(res.stderr, /\.git/);
  assert.equal(existsSync(join(site, 'src/content/docs/docs/ok.md')), false);
});

test('refuses a .git file that is a symbolic link', (t) => {
  const { root, repo, site } = makeFixtureRepo(t);
  const gitFile = join(root, 'gitfile');
  writeFileSync(gitFile, 'gitdir: /somewhere\n');
  rmSync(join(repo, '.git'), { recursive: true, force: true });
  symlinkSync(gitFile, join(repo, '.git'));
  const res = runCli(['--repo', repo, '--site-root', site]);
  assert.notEqual(res.status, 0);
  assert.match(res.stderr, /missing a real \.git entry/);
});

test('accepts a real .git file (linked worktree)', (t) => {
  const { root, repo, site } = makeFixtureRepo(t);
  writeFileSync(join(repo, 'docs/ok.md'), '# Public Guide\n');
  gitTrackAll(repo);
  const mainRepo = join(root, 'main-repo');
  mkdirSync(mainRepo);
  gitInit(mainRepo);
  git(mainRepo, ['-c', 'user.name=fixture', '-c', 'user.email=fixture@example.invalid', 'commit', '-q', '--allow-empty', '-m', 'init']);
  const wt = join(root, 'wt');
  git(mainRepo, ['worktree', 'add', '-q', wt]);
  rmSync(join(repo, '.git'), { recursive: true, force: true });
  renameSync(join(wt, '.git'), join(repo, '.git'));
  rmSync(wt, { recursive: true, force: true });
  git(repo, ['add', '-A', '--', '.']);
  const res = runCli(['--repo', repo, '--site-root', site]);
  assert.equal(res.status, 0, res.stderr);
  assert.equal(existsSync(join(site, 'src/content/docs/docs/ok.md')), true);
});

test('refuses modules whose path merely contains canton-dx', (t) => {
  for (const mod of ['example.com/fake-canton-dx', 'github.com/example/not-canton-dx-fork', 'github.com/spinnaker-wind/canton-dx-fork', 'github.com/spinnaker-wind/canton-dx/v2']) {
    const { repo, site } = makeFixtureRepo(t);
    writeFileSync(join(repo, 'go.mod'), 'module ' + mod + '\n\ngo 1.24\n');
    const res = runCli(['--repo', repo, '--site-root', site]);
    assert.notEqual(res.status, 0, mod);
    assert.match(res.stderr, /does not declare module github\.com\/spinnaker-wind\/canton-dx/, mod);
  }
});

test('copies only git-tracked Markdown; untracked .md files are not copied', (t) => {
  const { repo, site } = makeFixtureRepo(t);
  writeFileSync(join(repo, 'docs/tracked.md'), '# Tracked\n');
  writeFileSync(join(repo, 'examples/ex1/README.md'), '# Example\n');
  gitTrackAll(repo);
  writeFileSync(join(repo, 'docs/untracked.md'), '# Untracked Draft\n');
  mkdirSync(join(repo, 'examples/ex2'), { recursive: true });
  writeFileSync(join(repo, 'examples/ex2/README.md'), '# Untracked Example\n');

  const res = runCli(['--repo', repo, '--site-root', site]);
  assert.equal(res.status, 0, res.stderr);
  assert.equal(existsSync(join(site, 'src/content/docs/docs/tracked.md')), true);
  assert.equal(existsSync(join(site, 'src/content/docs/examples/ex1/index.md')), true);
  assert.equal(existsSync(join(site, 'src/content/docs/docs/untracked.md')), false);
  assert.equal(existsSync(join(site, 'src/content/docs/examples/ex2')), false);
});

test('excludes docs/spikes/** alongside docs/internal/**, even when tracked', (t) => {
  const { repo, site } = makeFixtureRepo(t);
  mkdirSync(join(repo, 'docs/spikes'), { recursive: true });
  writeFileSync(join(repo, 'docs/spikes/spike.md'), '# Spike Notes\n');
  writeFileSync(join(repo, 'docs/internal/private.md'), '# Internal Plan\n');
  writeFileSync(join(repo, 'docs/guide.md'), '# Guide\n\nSee [spike](./spikes/spike.md).\n');
  gitTrackAll(repo);

  const res = runCli(['--repo', repo, '--site-root', site]);
  assert.equal(res.status, 0, res.stderr);
  assert.equal(existsSync(join(site, 'src/content/docs/docs/guide.md')), true);
  assert.equal(existsSync(join(site, 'src/content/docs/docs/spikes')), false);
  assert.equal(existsSync(join(site, 'src/content/docs/docs/internal')), false);
});

test('isSafeRel and safeResolveUnder reject .., backslashes, and absolute paths', () => {
  assert.equal(isSafeRel('docs/quickstart.md'), true);
  assert.equal(isSafeRel(''), false);
  assert.equal(isSafeRel('../secret.md'), false);
  assert.equal(isSafeRel('docs/../../etc/passwd'), false);
  assert.equal(isSafeRel('docs\\quickstart.md'), false);
  assert.equal(isSafeRel('docs\\..\\secret.md'), false);
  assert.equal(isSafeRel('/etc/passwd'), false);
  assert.equal(isSafeRel('docs/file\0.md'), false);

  assert.equal(safeResolveUnder('/tmp/base', '../escape'), null);
  assert.equal(safeResolveUnder('/tmp/base', '/etc/passwd'), null);
  assert.equal(safeResolveUnder('/tmp/base', 'docs\\escape'), null);
  assert.equal(safeResolveUnder('/tmp/base', 'docs/ok.md'), '/tmp/base/docs/ok.md');
});

test('skips symlinks for files, nested dirs, and top-level docs/examples/corpus dirs', (t) => {
  const { root, repo, site } = makeFixtureRepo(t);
  const outside = join(root, 'outside.md');
  writeFileSync(outside, '# Secret Outside\n\nShould never be copied.\n');
  const outsideDir = join(root, 'outside-dir');
  mkdirSync(outsideDir);
  writeFileSync(join(outsideDir, 'leak.md'), '# Dir Leak\n');

  writeFileSync(join(repo, 'docs/ok.md'), '# Public Guide\n\nBody text.\n');
  symlinkSync(outside, join(repo, 'docs/symlink-file.md'));
  symlinkSync(outsideDir, join(repo, 'docs/symlink-dir'));

  gitTrackAll(repo);
  // Replace top-level examples with a symlink to outsideDir (after tracking).
  rmSync(join(repo, 'examples'), { recursive: true, force: true });
  symlinkSync(outsideDir, join(repo, 'examples'));

  const res = runCli(['--repo', repo, '--site-root', site]);
  assert.equal(res.status, 0, res.stderr);

  assert.equal(existsSync(join(site, 'src/content/docs/docs/ok.md')), true);
  assert.equal(existsSync(join(site, 'src/content/docs/docs/symlink-file.md')), false);
  assert.equal(existsSync(join(site, 'src/content/docs/docs/symlink-dir')), false);
  assert.equal(existsSync(join(site, 'src/content/docs/examples')), false);
});

test('excludes docs/internal/** and strips duplicate H1 into frontmatter', (t) => {
  const { repo, site } = makeFixtureRepo(t);
  writeFileSync(join(repo, 'docs/internal/private.md'), '# Internal Plan\n\nDo not publish.\n');
  writeFileSync(
    join(repo, 'docs/guide.md'),
    '# Getting Started\n\nSee [internal](./internal/private.md) and [outside](../../../etc/passwd).\n\n## Next\n\n```md\n# Not an H1\n```\n'
  );
  gitTrackAll(repo);

  const res = runCli(['--repo', repo, '--site-root', site]);
  assert.equal(res.status, 0, res.stderr);

  assert.equal(existsSync(join(site, 'src/content/docs/docs/internal')), false);
  const out = readFileSync(join(site, 'src/content/docs/docs/guide.md'), 'utf8');
  assert.match(out, /^---\ntitle: "Getting Started"\ndescription: "See internal and outside\."\n---\n/);
  assert.equal(/^# Getting Started/m.test(out), false);
  assert.match(out, /# Not an H1/);
  // Internal and traversal links stripped to plain text
  assert.equal(out.includes('internal/private.md'), false);
  assert.equal(out.includes('etc/passwd'), false);
  assert.match(out, /See internal and outside\./);
});

test('extractTitleAndStripH1 ignores fenced headings', () => {
  const { title, body } = extractTitleAndStripH1('```sh\n# comment\n```\n\n# Real Title\n\nBody\n', 'fallback');
  assert.equal(title, 'Real Title');
  assert.match(body, /# comment/);
  assert.equal(/^# Real Title/m.test(body), false);
});
