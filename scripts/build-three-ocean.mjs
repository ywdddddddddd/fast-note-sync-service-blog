#!/usr/bin/env node
/**
 * Reproducible tree-shaking build for internal/routers/assets/three_ocean.min.js
 *
 * Usage:
 *   THREE_BUILD_DIR=/path/to/dir-with-node_modules node scripts/build-three-ocean.mjs
 *   node scripts/build-three-ocean.mjs --three-dir=/path/to/dir-with-node_modules
 *
 * The build directory must contain:
 *   three@0.170.0
 *   esbuild
 *
 * No repository package.json / node_modules is touched.
 */

import fs from 'node:fs';
import path from 'node:path';
import zlib from 'node:zlib';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { createRequire } from 'node:module';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const repoRoot = path.resolve(__dirname, '..');

function parseArgs(argv) {
  const out = {};
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a.startsWith('--three-dir=')) out.threeDir = a.slice('--three-dir='.length);
    else if (a === '--three-dir' && argv[i + 1]) out.threeDir = argv[++i];
    else if (a.startsWith('--out=')) out.out = a.slice('--out='.length);
    else if (a === '--out' && argv[i + 1]) out.out = argv[++i];
  }
  return out;
}

const args = parseArgs(process.argv.slice(2));
const buildDir = path.resolve(args.threeDir || process.env.THREE_BUILD_DIR || repoRoot);
const outPath = path.resolve(args.out || path.join(repoRoot, 'internal/routers/assets/three_ocean.min.js'));
const warpFlightPath = path.join(repoRoot, 'internal/routers/assets/warp_flight.js');

function findNodeModules(base) {
  const candidates = [
    path.join(base, 'node_modules'),
    base,
  ];
  for (const c of candidates) {
    if (fs.existsSync(path.join(c, 'three', 'package.json'))) return c;
  }
  throw new Error(`Cannot find three package under ${base} (looked in node_modules/three and three)`);
}

const nodeModulesDir = findNodeModules(buildDir);
const threePkgPath = path.join(nodeModulesDir, 'three', 'package.json');
const threePkg = JSON.parse(fs.readFileSync(threePkgPath, 'utf8'));
if (threePkg.version !== '0.170.0') {
  throw new Error(`Expected three@0.170.0, found ${threePkg.version}`);
}

const requireFromBuild = createRequire(path.join(nodeModulesDir, '..', 'package.json'));
let esbuild;
try {
  esbuild = requireFromBuild('esbuild');
} catch (e) {
  throw new Error(`Cannot load esbuild from ${nodeModulesDir}: ${e.message}`);
}

// Exact alias -> three@0.170.0 named export mapping.
// Verified against the legacy three_ocean.min.js export table + warp_flight.js call signatures.
const ALIAS_MAP = {
  $t: 'Float32BufferAttribute',
  An: 'CylinderGeometry',
  Ar: 'FogExp2',
  Be: 'Quaternion',
  Cr: 'Sprite',
  Dr: 'DirectionalLight',
  Ee: 'Vector4',
  Fl: 'PCFSoftShadowMap',
  Fr: 'CircleGeometry',
  Hn: 'UnsignedByteType',
  Ir: 'Scene',
  Ke: 'MeshBasicMaterial',
  Ki: 'InstancedMesh',
  Le: 'Object3D',
  Ln: 'Plane',
  Ls: 'DepthTexture',
  Nr: 'Points',
  Pr: 'PointLight',
  Qo: 'TextureLoader',
  Ur: 'HemisphereLight',
  Us: 'IcosahedronGeometry',
  Ve: 'DoubleSide',
  Xt: 'Color',
  Ye: 'PerspectiveCamera',
  _f: 'DynamicDrawUsage',
  _n: 'Group',
  an: 'ShaderMaterial',
  cn: 'BackSide',
  de: 'BufferGeometry',
  dn: 'MeshStandardMaterial',
  es: 'HalfFloatType',
  fe: 'Matrix4',
  ii: 'UnsignedIntType',
  ko: 'WebGLRenderer',
  kr: 'RingGeometry',
  mi: 'MeshLambertMaterial',
  ni: 'RepeatWrapping',
  oi: 'MathUtils',
  pi: 'SphereGeometry',
  si: 'TorusGeometry',
  sn: 'SRGBColorSpace',
  un: 'PlaneGeometry',
  we: 'Mesh',
  wn: 'WebGLRenderTarget',
  wt: 'Vector2',
  ye: 'Matrix3',
  yn: 'Euler',
  yr: 'AdditiveBlending',
  z: 'Vector3',
  ze: 'BufferAttribute',
  zi: 'CanvasTexture',
  zn: 'BoxGeometry',
  zr: 'CatmullRomCurve3',
  zs: 'SpriteMaterial',
};

// Properties used on `is` namespace inside zm() in warp_flight.js.
const IS_KEYS = [
  'AdditiveBlending',
  'BoxGeometry',
  'BufferGeometry',
  'CanvasTexture',
  'CatmullRomCurve3',
  'CircleGeometry',
  'Color',
  'CylinderGeometry',
  'DoubleSide',
  'Euler',
  'Float32BufferAttribute',
  'FrontSide',
  'Group',
  'Matrix4',
  'Mesh',
  'MeshBasicMaterial',
  'MeshStandardMaterial',
  'Path',
  'PlaneGeometry',
  'Quaternion',
  'SRGBColorSpace',
  'Shape',
  'ShapeGeometry',
  'TorusGeometry',
  'TubeGeometry',
  'Vector3',
];

// 1. Parse warp_flight.js for declared and referenced T.<alias> symbols.
const warpSrc = fs.readFileSync(warpFlightPath, 'utf8');
const declaredAliases = new Set();
for (const m of warpSrc.matchAll(/var\s+([A-Za-z0-9_$]+)\s*=\s*T\.([A-Za-z0-9_$]+)\s*;/g)) {
  if (m[1] !== m[2]) {
    throw new Error(`Alias mismatch in warp_flight.js: var ${m[1]}=T.${m[2]}`);
  }
  declaredAliases.add(m[1]);
}

// Local variables named T in scene code: T.uuid (material param) and T.value (uniform).
const LOCAL_T_PROPS = new Set(['uuid', 'value']);
const referencedAliases = new Set();
for (const m of warpSrc.matchAll(/\bT\.([A-Za-z0-9_$]+)/g)) {
  const prop = m[1];
  if (LOCAL_T_PROPS.has(prop)) continue;
  referencedAliases.add(prop);
}

for (const a of referencedAliases) {
  if (!declaredAliases.has(a)) {
    throw new Error(`warp_flight.js references T.${a} without a var ${a}=T.${a}; declaration`);
  }
}
for (const a of declaredAliases) {
  if (a === 'is') continue;
  if (!ALIAS_MAP[a]) {
    throw new Error(`No three@0.170.0 mapping for alias T.${a}`);
  }
}

// 2. Verify all mapped exports + IS_KEYS exist in three@0.170.0.
const threeModuleUrl = pathToFileURL(path.join(nodeModulesDir, 'three', 'build', 'three.module.js')).href;
const THREE = await import(threeModuleUrl);
if (THREE.REVISION !== '170') {
  throw new Error(`Expected three REVISION 170, got ${THREE.REVISION}`);
}
for (const [alias, exportName] of Object.entries(ALIAS_MAP)) {
  if (!(exportName in THREE)) {
    throw new Error(`three@0.170.0 missing export ${exportName} (for alias ${alias})`);
  }
}
for (const k of IS_KEYS) {
  if (!(k in THREE)) {
    throw new Error(`three@0.170.0 missing is-namespace export ${k}`);
  }
}

// 3. Build entry source with exact named exports.
const importNames = new Set(Object.values(ALIAS_MAP));
for (const k of IS_KEYS) importNames.add(k);
importNames.add('REVISION');

const importLines = [...importNames]
  .sort()
  .map((n) => {
    const local = Object.entries(ALIAS_MAP).find(([, v]) => v === n)?.[0];
    return local ? `  ${n} as ${local}` : `  ${n}`;
  });

const isObjLines = IS_KEYS.map((k) => {
  const local = Object.entries(ALIAS_MAP).find(([, v]) => v === k)?.[0];
  return `  ${k}: ${local || k}`;
});

const exportLines = ['__rev: REVISION'];
for (const a of [...declaredAliases].sort()) {
  exportLines.push(a === 'is' ? 'is' : `${a}`);
}

const entryCode = `import {\n${importLines.join(',\n')}\n} from 'three';\n\nconst is = {\n${isObjLines.join(',\n')}\n};\n\nwindow.__OCEAN_THREE = {\n${exportLines.join(',\n')}\n};\n`;

// 4. Bundle with esbuild (IIFE, minified, ES2020).
const result = await esbuild.build({
  stdin: {
    contents: entryCode,
    resolveDir: nodeModulesDir,
    sourcefile: 'three-ocean-entry.js',
    loader: 'js',
  },
  bundle: true,
  minify: true,
  format: 'iife',
  target: ['es2020'],
  legalComments: 'none',
  write: false,
});

if (!result.outputFiles || result.outputFiles.length !== 1) {
  throw new Error('esbuild did not produce a single output file');
}
const newCode = result.outputFiles[0].text;

// 5. Record old size before overwriting.
let oldCode = '';
if (fs.existsSync(outPath)) oldCode = fs.readFileSync(outPath, 'utf8');

// 6. Validate generated bundle by executing it in a sandboxed VM.
const vm = await import('node:vm');
const sandbox = {
  window: {},
  self: {},
  document: { createElementNS: () => ({}) },
  console,
  Math,
  Float32Array,
  Uint16Array,
  Uint32Array,
  Int32Array,
  Uint8Array,
  ArrayBuffer,
  DataView,
  Map,
  Set,
  Promise,
  setTimeout,
  clearTimeout,
  performance: { now: () => 0 },
};
sandbox.window = sandbox;
sandbox.self = sandbox;
vm.runInNewContext(newCode, sandbox, { filename: 'three_ocean.min.js' });

const O = sandbox.window.__OCEAN_THREE;
if (!O || typeof O !== 'object') {
  throw new Error('Generated bundle did not define window.__OCEAN_THREE');
}
if (O.__rev !== '170') {
  throw new Error(`Generated bundle __rev = ${O.__rev}, want 170`);
}

const expectedType = (v) => {
  if (typeof v === 'function') {
    return v.prototype && Object.getOwnPropertyNames(v.prototype).length > 1 ? 'class' : 'function';
  }
  return typeof v;
};

for (const a of referencedAliases) {
  if (!(a in O)) {
    throw new Error(`Generated window.__OCEAN_THREE missing referenced alias T.${a}`);
  }
  if (a === 'is') {
    if (typeof O.is !== 'object' || O.is === null) {
      throw new Error('Generated window.__OCEAN_THREE.is is not an object');
    }
    for (const k of IS_KEYS) {
      if (!(k in O.is)) throw new Error(`Generated window.__OCEAN_THREE.is missing ${k}`);
      if (typeof O.is[k] !== typeof THREE[k]) {
        throw new Error(`Generated is.${k} type ${typeof O.is[k]} != three type ${typeof THREE[k]}`);
      }
    }
    continue;
  }
  const exportName = ALIAS_MAP[a];
  const expected = THREE[exportName];
  const actual = O[a];
  if (typeof actual !== typeof expected) {
    throw new Error(`Alias T.${a} (${exportName}) type mismatch: got ${typeof actual}, want ${typeof expected}`);
  }
  if (typeof expected === 'number' || typeof expected === 'string') {
    if (actual !== expected) {
      throw new Error(`Alias T.${a} (${exportName}) value mismatch: got ${actual}, want ${expected}`);
    }
  } else if (typeof expected === 'function') {
    if (!actual) throw new Error(`Alias T.${a} (${exportName}) is falsy`);
  }
}

// 7. Write output.
fs.writeFileSync(outPath, newCode, 'utf8');

const oldRaw = Buffer.byteLength(oldCode, 'utf8');
const newRaw = Buffer.byteLength(newCode, 'utf8');
const oldGzip = oldCode ? zlib.gzipSync(Buffer.from(oldCode), { level: 9 }).length : 0;
const newGzip = zlib.gzipSync(Buffer.from(newCode), { level: 9 }).length;

console.log(`three_ocean.min.js built successfully`);
console.log(`  declared aliases: ${declaredAliases.size}, referenced aliases: ${referencedAliases.size}`);
console.log(`  old: raw ${oldRaw} B, gzip ${oldGzip} B`);
console.log(`  new: raw ${newRaw} B, gzip ${newGzip} B`);
if (oldRaw) {
  console.log(`  saved: raw ${(100 * (1 - newRaw / oldRaw)).toFixed(1)}%, gzip ${(100 * (1 - newGzip / oldGzip)).toFixed(1)}%`);
}
