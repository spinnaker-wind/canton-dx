// scripts/sync-content.mjs for the canton-dx Starlight docs site (Phase 1, #427).
import { cpSync, mkdirSync, readFileSync, writeFileSync, rmSync, lstatSync, readdirSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import { dirname, join, posix, resolve, isAbsolute, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

export const BASE = '/canton-dx';

export function isSafeRel(rel) {
  if (typeof rel !== 'string' || rel.length === 0) return false;
  if (rel.includes('\0') || rel.includes('\\')) return false;
  if (isAbsolute(rel) || rel.startsWith('/')) return false;
  const parts = rel.split(/[\\/]/);
  if (parts.includes('..')) return false;
  return true;
}

export function safeResolveUnder(baseDir, rel) {
  if (!isSafeRel(rel)) return null;
  const root = resolve(baseDir);
  const full = resolve(root, rel);
  if (full !== root && !full.startsWith(root + sep)) return null;
  return full;
}

// lstat of baseDir/rel without following the final component; null if missing or unsafe.
function lstatUnder(baseDir, rel) {
  const full = safeResolveUnder(baseDir, rel);
  if (!full) return null;
  try { return { full, st: lstatSync(full) }; } catch { return null; }
}

// True when any directory between baseDir and rel (not rel itself) is a symbolic link.
function parentIsSymlink(baseDir, rel) {
  const parts = rel.split('/');
  let cur = '';
  for (const part of parts.slice(0, -1)) {
    cur = cur ? cur + '/' + part : part;
    const e = lstatUnder(baseDir, cur);
    if (!e || e.st.isSymbolicLink() || !e.st.isDirectory()) return true;
  }
  return false;
}

export function isRealDirUnder(baseDir, rel) {
  const e = lstatUnder(baseDir, rel);
  if (!e || e.st.isSymbolicLink() || !e.st.isDirectory()) return null;
  if (parentIsSymlink(baseDir, rel)) return null;
  return e.full;
}

export function regularFileUnder(baseDir, rel) {
  const e = lstatUnder(baseDir, rel);
  if (!e || e.st.isSymbolicLink() || !e.st.isFile()) return null;
  if (parentIsSymlink(baseDir, rel)) return null;
  return e.full;
}

// The .git entry must be a real directory, or a regular file for linked
// worktrees. A symbolic link is refused (existsSync would follow it).
export function hasRealGitEntry(repo) {
  let st;
  try { st = lstatSync(join(repo, '.git')); } catch { return false; }
  return !st.isSymbolicLink() && (st.isDirectory() || st.isFile());
}

export const MODULE_DECL = /^module[ \t]+github\.com\/spinnaker-wind\/canton-dx[ \t]*\r?$/m;

// Markdown the site publishes, limited to files git tracks.
export function isPublishedSource(rel) {
  if (rel === 'docs/internal' || rel.startsWith('docs/internal/')) return false;
  if (rel === 'docs/spikes' || rel.startsWith('docs/spikes/')) return false;
  if (['CONTRIBUTING.md', 'SECURITY.md', 'CHANGELOG.md'].includes(rel)) return true;
  if (/^docs\/.+\.md$/.test(rel)) return true;
  if (rel === 'examples/README.md' || /^examples\/[^/]+\/README\.md$/.test(rel)) return true;
  if (rel === 'corpus/README.md' || /^corpus\/[^/]+\/README\.md$/.test(rel)) return true;
  return false;
}

export function listTrackedFiles(repo) {
  // Fixed argument list, no shell. GIT_DIR/GIT_WORK_TREE from the environment
  // are ignored so the listing always describes the repository at repo.
  const env = { ...process.env };
  delete env.GIT_DIR;
  delete env.GIT_WORK_TREE;
  delete env.GIT_INDEX_FILE;
  let out;
  try {
    out = execFileSync('git', ['-C', repo, 'ls-files', '-z'], { encoding: 'utf8', env, stdio: ['ignore', 'pipe', 'pipe'] });
  } catch {
    throw new Error('git ls-files failed in ' + repo);
  }
  return out.split('\0').filter(Boolean);
}


export function extractDescription(rawBody, title, rel) {
  const lines = rawBody.split(/\r?\n/);
  let inFence = false;
  let inComment = false;
  const para = [];
  for (const rawLine of lines) {
    const trimmed = rawLine.trim();
    if (trimmed.startsWith('```')) { inFence = !inFence; continue; }
    if (inFence) continue;
    if (trimmed.startsWith('<!--')) {
      if (!trimmed.includes('-->')) inComment = true;
      continue;
    }
    if (inComment) {
      if (trimmed.includes('-->')) inComment = false;
      continue;
    }
    if (trimmed === '') {
      if (para.length > 0) break;
      continue;
    }
    if (/^(#{1,6}\s|>|\||[-*]\s|import\s|<div|<section)/.test(trimmed)) {
      if (para.length > 0) break;
      continue;
    }
    para.push(trimmed);
  }
  let text = para.join(' ')
    .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
    .replace(/\*\*([^*]+)\*\*/g, '$1')
    .replace(/\*([^*]+)\*/g, '$1')
    .replace(/`([^`]+)`/g, '$1')
    .replace(/<[^>]+>/g, '')
    .replace(/\s+/g, ' ')
    .trim();
  if (!text || text.length < 25) {
    text = title + ' — canton-dx documentation (' + rel + ').';
  }
  if (text.length > 160) {
    text = text.slice(0, 157).replace(/\s+\S*$/, '') + '...';
  }
  return text;
}

export function extractTitleAndStripH1(raw, fallbackTitle) {
  const lines = raw.split(/\r?\n/);
  let title = fallbackTitle;
  let stripped = false;
  const out = [];
  let inFence = false;
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (line.trim().startsWith('```')) inFence = !inFence;
    if (!inFence && !stripped && /^#\s+(.+)$/.test(line)) {
      const m = line.match(/^#\s+(.+)$/);
      title = m[1].replace(/`/g, '').trim();
      stripped = true;
      if (i + 1 < lines.length && lines[i + 1].trim() === '') i++;
      continue;
    }
    out.push(line);
  }
  return { title, body: out.join('\n') };
}

function escapeMdxInText(body) {
  const lines = body.split('\n');
  let inFence = false;
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (line.trim().startsWith('```')) { inFence = !inFence; continue; }
    if (inFence) continue;
    const parts = line.split(/(`[^`]+`)/g);
    for (let j = 0; j < parts.length; j += 2) {
      parts[j] = parts[j].replace(/\{/g, '&#123;').replace(/\}/g, '&#125;');
    }
    lines[i] = parts.join('');
  }
  return lines.join('\n');
}

function enhanceTourMdx(body) {
  let out = escapeMdxInText(body);
  const imports = "import LeakCatchDiagram from '../../../components/LeakCatchDiagram.astro';\n\n";
  const metaBar = '<div class="cdx-tour-meta" role="note" aria-label="Tour overview">' +
    '<span class="cdx-tour-meta-pill">No install needed</span>' +
    '<span class="cdx-tour-meta-pill">~2 minutes</span>' +
    '<span class="cdx-tour-meta-pill">Captured cdx output</span>' +
    '</div>\n\n';
  const noticeAnchor = 'Notice the exit code: `1`, even though every step line reads `pass`.';
  const calloutBlock = '\n<div class="cdx-tour-callout" role="note" aria-label="Invariant failure summary">' +
    '<div class="cdx-tour-callout-head"><span>Why every step reads <code>pass</code> while the run exits <code>1</code></span></div>' +
    '<div class="cdx-tour-pill-row">' +
    '<span class="cdx-pill-ok">create-market: pass</span>' +
    '<span class="cdx-pill-ok">deposit: pass</span>' +
    '<span class="cdx-pill-ok">borrow: pass</span>' +
    '<span class="cdx-pill-ok">repay: pass</span>' +
    '<span class="cdx-pill-leak">invariants[1].never: FAIL (OBSERVED-PRESENT) · exit 1</span>' +
    '</div>' +
    '<p style="margin:0;font-size:0.9rem;">Step lines report only each step\'s execution status and its built-in runner assertions (<code>&lt;id&gt;.fails</code> and <code>&lt;id&gt;.observe</code>), not <code>expect.*</code> assertions or top-level <code>invariants</code>. The JSON and JUnit reports name the broken invariant, and exit <code>1</code> fails CI.</p>' +
    '</div>\n';
  const idx = out.indexOf(noticeAnchor);
  if (idx !== -1) {
    const lineEnd = out.indexOf('\n', idx);
    out = out.slice(0, lineEnd + 1) + calloutBlock + out.slice(lineEnd + 1);
  }
  const scopeHeading = '## What a passing run does not prove';
  const scopeIdx = out.indexOf(scopeHeading);
  if (scopeIdx !== -1) {
    out = out.slice(0, scopeIdx) + '<LeakCatchDiagram />\n\n' + out.slice(scopeIdx);
    // Duplicated C-11 figure (first-client UI fix). Section 5 of the tour ends with a
    // `text` code block that prints the C11:Guarded before-and-after matrix, and the
    // LeakCatchDiagram inserted just above shows exactly the same matrix as a diagram.
    // Keep the diagram and drop the code block from the site copy only, and only when
    // the diagram was inserted, so the reader never loses the information. The source
    // docs/tour.md keeps the code block for readers of the repository Markdown.
    // The sentence that introduces the block ends with a colon; it now introduces the
    // diagram, so the colon becomes a full stop.
    const c11CodeBlock =
      '```text\n' +
      '# Before\n' +
      '  template     Alice    Bob      Carol\n' +
      '  C11:Guarded  visible  visible  not visible\n' +
      '\n' +
      '# After\n' +
      '  template     Alice    Bob      Carol\n' +
      '  C11:Guarded  visible  visible  visible\n' +
      '```\n';
    const blockIdx = out.indexOf(c11CodeBlock);
    if (blockIdx !== -1 && blockIdx < out.indexOf('<LeakCatchDiagram />')) {
      out = out.slice(0, blockIdx) + out.slice(blockIdx + c11CodeBlock.length);
      const intro = "shows Carol's column change:";
      const introIdx = out.lastIndexOf(intro, blockIdx);
      if (introIdx !== -1) {
        out = out.slice(0, introIdx) + "shows Carol's column change." + out.slice(introIdx + intro.length);
      }
    }
  }
  return imports + metaBar + out;
}

function enhanceVisibilityMdx(body) {
  let out = escapeMdxInText(body);
  const imports = "import ObservedDerivedDiagram from '../../../../components/ObservedDerivedDiagram.astro';\nimport MarketBorrowDiagram from '../../../../components/MarketBorrowDiagram.astro';\n\n";
  const sIdx = out.indexOf('## Stakeholders, informees, and witnesses');
  if (sIdx !== -1) out = out.slice(0, sIdx) + '<ObservedDerivedDiagram />\n\n' + out.slice(sIdx);
  const aIdx = out.indexOf('## How an assertion uses the two views');
  if (aIdx !== -1) out = out.slice(0, aIdx) + '<MarketBorrowDiagram />\n\n' + out.slice(aIdx);
  return imports + out;
}

function enhanceTutorial2Mdx(body) {
  let out = escapeMdxInText(body);
  const imports = "import LeakCatchDiagram from '../../../../components/LeakCatchDiagram.astro';\n\n";
  const idx = out.indexOf('## 3. Plant the leak in a copy');
  if (idx !== -1) out = out.slice(0, idx) + '<LeakCatchDiagram />\n\n' + out.slice(idx);
  return imports + out;
}

// GitHub base for repository files that the site does not publish as pages.
export const GITHUB_REPO = 'https://github.com/spinnaker-wind/canton-dx';
export const GITHUB_REF = 'v0.2.0';

let trackedCache = null;
let trackedRoot = null;
function trackedSet(repo) {
  if (trackedCache && trackedRoot === repo) return trackedCache;
  trackedCache = new Set(listTrackedFiles(repo));
  trackedRoot = repo;
  return trackedCache;
}

// Returns a GitHub URL for targetRel when it is a tracked file, or a directory
// that holds tracked files; otherwise null. targetRel may end in ":N" or ":N-M".
export function githubTargetFor(repo, targetRel) {
  const tracked = trackedSet(repo);
  let rel = targetRel;
  let anchor = '';
  const m = /^(.*?):([0-9]+)(?:-([0-9]+))?$/.exec(rel);
  if (m && !tracked.has(rel)) {
    rel = m[1];
    anchor = '#L' + m[2] + (m[3] ? '-L' + m[3] : '');
  }
  if (!isSafeRel(rel)) return null;
  if (tracked.has(rel)) return GITHUB_REPO + '/blob/' + GITHUB_REF + '/' + rel + anchor;
  const prefix = rel + '/';
  for (const t of tracked) {
    if (t.startsWith(prefix)) return GITHUB_REPO + '/tree/' + GITHUB_REF + '/' + rel;
  }
  return null;
}

export function routeForDest(destRel) {
  let r = destRel.replace(/\.(md|mdx)$/i, '');
  if (r === 'index') return BASE + '/';
  if (r.endsWith('/index')) r = r.slice(0, -'/index'.length);
  return BASE + '/' + r.toLowerCase() + '/';
}

export function destForSource(rel) {
  if (rel === 'CONTRIBUTING.md') return 'contributing.md';
  if (rel === 'SECURITY.md') return 'security.md';
  if (rel === 'CHANGELOG.md') return 'changelog.md';
  if (rel === 'docs/tour.md') return 'docs/tour.mdx';
  if (rel === 'docs/concepts/how-cdx-decides-visibility.md') return 'docs/concepts/how-cdx-decides-visibility.mdx';
  if (rel === 'docs/tutorials/02-catch-a-privacy-leak.md') return 'docs/tutorials/02-catch-a-privacy-leak.mdx';
  if (rel.endsWith('/README.md')) return rel.slice(0, -'README.md'.length) + 'index.md';
  return rel;
}

export function syncContent({ repoDir, siteRoot }) {
  if (!repoDir) throw new Error('missing required --repo DIR');
  const repo = resolve(repoDir);
  if (!hasRealGitEntry(repo)) {
    throw new Error('repo missing a real .git entry (missing or a symbolic link): ' + repo);
  }
  const goModPath = regularFileUnder(repo, 'go.mod');
  if (!goModPath || !MODULE_DECL.test(readFileSync(goModPath, 'utf8'))) {
    throw new Error('repo go.mod does not declare module github.com/spinnaker-wind/canton-dx');
  }

  const resolvedSiteRoot = resolve(siteRoot);
  const outDocs = join(resolvedSiteRoot, 'src/content/docs');
  const publicDir = join(resolvedSiteRoot, 'public');
  mkdirSync(outDocs, { recursive: true });

  const sources = new Map();

  function addSource(rel) {
    if (!isSafeRel(rel)) throw new Error('unsafe path: ' + rel);
    if (rel === 'docs/internal' || rel.startsWith('docs/internal/')) return;
    const destRel = destForSource(rel);
    if (!isSafeRel(destRel)) throw new Error('unsafe destination path: ' + destRel);
    sources.set(rel, { destRel, route: routeForDest(destRel) });
  }

  // Only git-tracked Markdown is published; untracked or ignored files never are.
  for (const rel of listTrackedFiles(repo).sort()) {
    if (!isSafeRel(rel)) continue;
    if (!isPublishedSource(rel)) continue;
    if (!regularFileUnder(repo, rel)) continue; // skips symlinks and missing files
    addSource(rel);
  }

  const corpusDir = isRealDirUnder(repo, 'corpus');

  for (const entry of readdirSync(outDocs, { withFileTypes: true })) {
    if (entry.name === 'index.mdx' || entry.name === '404.mdx') continue;
    rmSync(join(outDocs, entry.name), { recursive: true, force: true });
  }

  const stats = { rewritten: 0, internalToText: 0, plainText: 0, llms: 0, github: 0 };

  function resolveLinkTarget(sourceRel, href) {
    if (!href || /^(https?:|mailto:|tel:|#)/i.test(href)) return null;
    const parts = href.split('#');
    const rawPath = parts[0];
    const hash = parts.length > 1 ? '#' + parts.slice(1).join('#') : '';
    const cleanPath = rawPath.replace(/\?.*$/, '');
    if (!cleanPath) return null;
    if (cleanPath.includes('\\')) { stats.plainText++; return { type: 'text' }; }
    const baseDir = posix.dirname(sourceRel);
    let targetRel = cleanPath.startsWith('/')
      ? posix.normalize(cleanPath.slice(1))
      : posix.normalize(posix.join(baseDir === '.' ? '' : baseDir, cleanPath));
    targetRel = targetRel.replace(/\/$/, '');
    if (targetRel === 'llms.txt') { stats.llms++; return { type: 'link', href: BASE + '/llms.txt' + hash }; }
    if (targetRel === 'README.md' || targetRel === '' || targetRel === '.') { stats.rewritten++; return { type: 'link', href: BASE + '/' + hash }; }
    if (!isSafeRel(targetRel)) { stats.plainText++; return { type: 'text' }; }
    if (targetRel === 'docs/internal' || targetRel.startsWith('docs/internal/')) { stats.internalToText++; return { type: 'text' }; }
    if (sources.has(targetRel)) { stats.rewritten++; return { type: 'link', href: sources.get(targetRel).route + hash }; }
    const folderReadme = posix.join(targetRel, 'README.md');
    if (sources.has(folderReadme)) { stats.rewritten++; return { type: 'link', href: sources.get(folderReadme).route + hash }; }
    if (targetRel === 'corpus') { stats.rewritten++; return { type: 'link', href: BASE + '/corpus/' + hash }; }
    // A link to a tracked repository file or directory that has no page on
    // the site (for example schemas/scenario.v1.json or go.mod) becomes a
    // link to that file on GitHub at the v0.1.0 tag, so readers can open it.
    // Internal design notes stay plain text. A trailing ":line" or
    // ":start-end" becomes a GitHub line anchor.
    if (!(targetRel === 'docs/internal' || targetRel.startsWith('docs/internal/'))) {
      const gh = githubTargetFor(repo, targetRel);
      if (gh) { stats.github = (stats.github || 0) + 1; return { type: 'link', href: gh + hash }; }
    }
    stats.plainText++;
    return { type: 'text' };
  }

  function rewriteLinksInMarkdown(sourceRel, body) {
    const lines = body.split('\n');
    let inFence = false;
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      if (line.trim().startsWith('```')) { inFence = !inFence; continue; }
      if (inFence) continue;
      lines[i] = line.replace(/(?<!!)\[([^\]]+)\]\(([^)\s]+)(?:\s+"[^"]*")?\)/g, (full, text, href) => {
        const res = resolveLinkTarget(sourceRel, href);
        if (!res) return full;
        if (res.type === 'link') return '[' + text + '](' + res.href + ')';
        return text;
      });
    }
    return lines.join('\n');
  }

  const titles = new Map();
  const usedDescriptions = new Set();
  for (const [rel, meta] of sources.entries()) {
    const full = regularFileUnder(repo, rel);
    if (!full) throw new Error('missing source: ' + rel);
    const raw = readFileSync(full, 'utf8');
    const fallback = rel.replace(/\/README\.md$/, '').replace(/\.md$/, '').split('/').pop();
    const { title, body } = extractTitleAndStripH1(raw, fallback);
    titles.set(rel, title);
    let desc = extractDescription(body, title, rel);
    if (usedDescriptions.has(desc)) {
      desc = title + ': ' + desc;
      if (desc.length > 160) desc = desc.slice(0, 157).replace(/\s+\S*$/, '') + '...';
    }
    if (usedDescriptions.has(desc)) {
      desc = title + ' (' + rel + ')';
    }
    usedDescriptions.add(desc);
    let processed = rewriteLinksInMarkdown(rel, body);
    if (rel === 'docs/tour.md') processed = enhanceTourMdx(processed);
    else if (rel === 'docs/concepts/how-cdx-decides-visibility.md') processed = enhanceVisibilityMdx(processed);
    else if (rel === 'docs/tutorials/02-catch-a-privacy-leak.md') processed = enhanceTutorial2Mdx(processed);
    let extraFm = '';
    if (rel === 'docs/quickstart.md') {
      extraFm = 'next:\n  label: "1. First privacy scenario"\n  link: "/canton-dx/docs/tutorials/01-first-privacy-scenario/"\n';
    }
    const frontmatter = '---\ntitle: ' + JSON.stringify(title) + '\ndescription: ' + JSON.stringify(desc) + '\n' + extraFm + '---\n\n';
    const dest = safeResolveUnder(outDocs, meta.destRel);
    if (!dest) throw new Error('unsafe destination path: ' + meta.destRel);
    mkdirSync(dirname(dest), { recursive: true });
    writeFileSync(dest, frontmatter + processed);
  }

  if (corpusDir && !sources.has('corpus/README.md')) {
    const cases = readdirSync(corpusDir, { withFileTypes: true })
      .filter((e) => e.isDirectory() && !e.isSymbolicLink())
      .map((e) => e.name)
      .sort();
    const lines = cases.map((c) => {
      const readmeRel = posix.join('corpus', c, 'README.md');
      if (sources.has(readmeRel)) {
        return '- [' + titles.get(readmeRel) + '](' + sources.get(readmeRel).route + ') — `corpus/' + c + '`';
      }
      return '- `corpus/' + c + '` (scenario and goldens in repository; see [Examples](' + BASE + '/examples/))';
    });
    const corpusIndex = '---\ntitle: "Conformance corpus"\ndescription: "Conformance corpus of nine Daml privacy scenarios in canton-dx."\n---\n\nCases in the `corpus/` folder of the `canton-dx` repository. Each case with a README has a page on this site.\n\n' + lines.join('\n') + '\n';
    const dest = safeResolveUnder(outDocs, 'corpus/index.md');
    if (!dest) throw new Error('unsafe destination path: corpus/index.md');
    mkdirSync(dirname(dest), { recursive: true });
    writeFileSync(dest, corpusIndex);
  }

  const llms = regularFileUnder(repo, 'llms.txt');
  if (llms) {
    mkdirSync(publicDir, { recursive: true });
    cpSync(llms, join(publicDir, 'llms.txt'));
  }

  return { pageCount: sources.size, stats };
}

function main() {
  const args = process.argv.slice(2);
  let repoArg = null;
  let siteRootArg = resolve(dirname(fileURLToPath(import.meta.url)), '..');
  for (let i = 0; i < args.length; i++) {
    if (args[i] === '--repo') {
      const val = args[i + 1];
      if (!val || val.startsWith('-')) {
        console.error('sync-content error: --repo requires a directory path');
        process.exit(1);
      }
      repoArg = val;
      i++;
    } else if (args[i] === '--site-root') {
      const val = args[i + 1];
      if (!val || val.startsWith('-')) {
        console.error('sync-content error: --site-root requires a directory path');
        process.exit(1);
      }
      siteRootArg = val;
      i++;
    }
  }
  if (!repoArg) {
    console.error('sync-content error: missing required --repo DIR');
    process.exit(1);
  }
  try {
    const { pageCount, stats } = syncContent({ repoDir: repoArg, siteRoot: siteRootArg });
    console.log(
      'Synced ' + pageCount + ' pages (+ corpus/index.md). Links: ' +
      stats.rewritten + ' rewritten, ' + stats.internalToText + ' internal->text, ' +
      stats.plainText + ' non-doc->text, ' + (stats.github || 0) + ' non-doc->github, ' + stats.llms + ' llms.txt.'
    );
  } catch (err) {
    console.error('sync-content error:', err instanceof Error ? err.message : String(err));
    process.exit(1);
  }
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main();
}
