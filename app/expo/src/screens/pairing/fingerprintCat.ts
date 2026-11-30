/**
 * Deterministic six-feature pixel cat mapping (`unic/fingerprint-cat/v1`) and
 * versioned verification QR payload (`unic-fp:v1:<32-HEX>`) shared by iOS & Android.
 */

type CatCoat = 0 | 1 | 2 | 3 | 4 | 5 | 6 | 7;

export interface CatFeatures {
  ears: 0 | 1 | 2 | 3; // 0: pointed, 1: round, 2: folded, 3: notched
  eyes: 0 | 1 | 2 | 3; // 0: open, 1: narrowed, 2: closed, 3: wink
  mouth: 0 | 1 | 2 | 3; // 0: smile, 1: openMouth, 2: tongueOut, 3: straightMouth
  tail: 0 | 1 | 2 | 3; // 0: raised, 1: straight, 2: curled, 3: short
  accessory: 0 | 1 | 2 | 3; // 0: none, 1: bell, 2: scarf, 3: bowTie
  coat: CatCoat;
}

export type VerificationQRStatus = 'match' | 'mismatch' | 'wrong_code' | 'invalid';

export const VERIFICATION_QR_PREFIX = 'unic-fp:v1:';
const CAT_DOMAIN_PREFIX = 'unic/fingerprint-cat/v1';
const LOCAL_AVATAR_DOMAIN_PREFIX = 'unic/local-device-avatar-cat/v1\0';
const HEX_32_RE = /^[0-9A-F]{32}$/;
const PAIR_CODE_RE = /^\d{3}[-\s]?\d{3}$/;

export function normalizeFingerprint(fp: string): string | null {
  const compact = fp.replace(/\s+/g, '').toUpperCase();
  return HEX_32_RE.test(compact) ? compact : null;
}

export function fingerprintGroups(fp: string): string[] {
  const compact = normalizeFingerprint(fp);
  if (!compact) {
    return fp.trim().split(/\s+/).filter(Boolean);
  }
  const out: string[] = [];
  for (let i = 0; i < 32; i += 4) {
    out.push(compact.slice(i, i + 4));
  }
  return out;
}

// Synchronous pure-TS SHA-256 so cat features render on the first frame without async flicker.
function sha256(bytes: Uint8Array): Uint8Array {
  const K = [
    0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
    0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
    0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
    0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
    0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
    0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
    0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
    0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
  ];
  const H = [
    0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a,
    0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19,
  ];
  const l = bytes.length;
  const pad = new Uint8Array(((l + 9 + 63) >> 6) << 6);
  pad.set(bytes);
  pad[l] = 0x80;
  const dv = new DataView(pad.buffer);
  dv.setUint32(pad.length - 4, (l * 8) >>> 0);
  dv.setUint32(pad.length - 8, Math.floor((l * 8) / 4294967296));
  const rotr = (x: number, n: number) => (x >>> n) | (x << (32 - n));
  const w = new Uint32Array(64);
  for (let o = 0; o < pad.length; o += 64) {
    for (let i = 0; i < 16; i++) w[i] = dv.getUint32(o + i * 4);
    for (let i = 16; i < 64; i++) {
      const s0 = rotr(w[i - 15], 7) ^ rotr(w[i - 15], 18) ^ (w[i - 15] >>> 3);
      const s1 = rotr(w[i - 2], 17) ^ rotr(w[i - 2], 19) ^ (w[i - 2] >>> 10);
      w[i] = (w[i - 16] + s0 + w[i - 7] + s1) >>> 0;
    }
    let [a, b, c, d, e, f, g, h] = H;
    for (let i = 0; i < 64; i++) {
      const S1 = rotr(e, 6) ^ rotr(e, 11) ^ rotr(e, 25);
      const ch = (e & f) ^ (~e & g);
      const t1 = (h + S1 + ch + K[i] + w[i]) >>> 0;
      const S0 = rotr(a, 2) ^ rotr(a, 13) ^ rotr(a, 22);
      const mj = (a & b) ^ (a & c) ^ (b & c);
      const t2 = (S0 + mj) >>> 0;
      h = g;
      g = f;
      f = e;
      e = (d + t1) >>> 0;
      d = c;
      c = b;
      b = a;
      a = (t1 + t2) >>> 0;
    }
    H[0] = (H[0] + a) >>> 0;
    H[1] = (H[1] + b) >>> 0;
    H[2] = (H[2] + c) >>> 0;
    H[3] = (H[3] + d) >>> 0;
    H[4] = (H[4] + e) >>> 0;
    H[5] = (H[5] + f) >>> 0;
    H[6] = (H[6] + g) >>> 0;
    H[7] = (H[7] + h) >>> 0;
  }
  const out = new Uint8Array(32);
  const outView = new DataView(out.buffer);
  for (let i = 0; i < 8; i++) outView.setUint32(i * 4, H[i]);
  return out;
}

export function catFeaturesOf(fp: string): CatFeatures | null {
  const compact = normalizeFingerprint(fp);
  if (!compact) return null;
  const prefixLen = CAT_DOMAIN_PREFIX.length;
  const input = new Uint8Array(prefixLen + 1 + 16);
  for (let i = 0; i < prefixLen; i++) {
    input[i] = CAT_DOMAIN_PREFIX.charCodeAt(i);
  }
  input[prefixLen] = 0;
  for (let i = 0; i < 16; i++) {
    input[prefixLen + 1 + i] = parseInt(compact.slice(i * 2, i * 2 + 2), 16);
  }
  return featuresFromDigest(sha256(input));
}

/** Matches the Desktop local avatar. The identifier is not a pairing fingerprint. */
export function localAvatarCatFeatures(deviceID: string): CatFeatures | null {
  const id = deviceID.trim();
  if (!id) return null;
  // Engine device IDs use ASCII base32.
  const input = Uint8Array.from(LOCAL_AVATAR_DOMAIN_PREFIX + id, (ch) => ch.charCodeAt(0));
  return featuresFromDigest(sha256(input));
}

function featuresFromDigest(d: Uint8Array): CatFeatures {
  // The 13th digest bit extends the original two-bit coat index.
  const coat = (((d[1] >> 4) & 3) | ((d[1] & 8) >> 1)) as CatCoat;
  return {
    ears: ((d[0] >> 6) & 3) as 0 | 1 | 2 | 3,
    eyes: ((d[0] >> 4) & 3) as 0 | 1 | 2 | 3,
    mouth: ((d[0] >> 2) & 3) as 0 | 1 | 2 | 3,
    tail: (d[0] & 3) as 0 | 1 | 2 | 3,
    accessory: ((d[1] >> 6) & 3) as 0 | 1 | 2 | 3,
    coat,
  };
}

export function verificationQRPayload(fp: string): string | null {
  const compact = normalizeFingerprint(fp);
  if (!compact) return null;
  return `${VERIFICATION_QR_PREFIX}${compact}`;
}

export function verifyQRPayload(scanned: string, expectedFP: string): VerificationQRStatus {
  const s = scanned.trim();
  if (!s) return 'invalid';
  if (s.startsWith('unic-pair:') || PAIR_CODE_RE.test(s)) {
    return 'wrong_code';
  }
  if (!s.startsWith(VERIFICATION_QR_PREFIX)) {
    return 'invalid';
  }
  const scannedFP = normalizeFingerprint(s.slice(VERIFICATION_QR_PREFIX.length));
  const expectedNorm = normalizeFingerprint(expectedFP);
  if (!scannedFP || !expectedNorm) return 'invalid';
  return scannedFP === expectedNorm ? 'match' : 'mismatch';
}

/* ================= Minimal QR Version 3-L (29x29) Encoder ================= */
// Supports byte-mode strings up to 53 bytes (unic-fp:v1:<32-HEX> is 43 bytes).
const GF_EXP = new Uint8Array(512);
const GF_LOG = new Uint8Array(256);
(() => {
  let x = 1;
  for (let i = 0; i < 255; i++) {
    GF_EXP[i] = x;
    GF_LOG[x] = i;
    x <<= 1;
    if (x & 0x100) x ^= 0x11d;
  }
  for (let i = 255; i < 512; i++) GF_EXP[i] = GF_EXP[i - 255];
})();

function gfMul(a: number, b: number): number {
  if (a === 0 || b === 0) return 0;
  return GF_EXP[GF_LOG[a] + GF_LOG[b]];
}

function rsGeneratorPoly(deg: number): Uint8Array {
  let g: Uint8Array = new Uint8Array([1]);
  for (let i = 0; i < deg; i++) {
    const next = new Uint8Array(g.length + 1);
    const factor = GF_EXP[i];
    for (let j = 0; j < g.length; j++) {
      next[j] ^= g[j];
      next[j + 1] ^= gfMul(g[j], factor);
    }
    g = next;
  }
  return g;
}

function rsComputeECC(data: Uint8Array, eccLen: number): Uint8Array {
  const gen = rsGeneratorPoly(eccLen);
  const res = new Uint8Array(data.length + eccLen);
  res.set(data);
  for (let i = 0; i < data.length; i++) {
    const coef = res[i];
    if (coef !== 0) {
      for (let j = 0; j < gen.length; j++) {
        res[i + j] ^= gfMul(gen[j], coef);
      }
    }
  }
  return res.slice(data.length);
}

const FORMAT_BITS_L = [
  0x77c4, 0x72f3, 0x7daa, 0x789d, 0x662f, 0x6318, 0x6c41, 0x6976,
];

export function encodeQRMatrix(text: string): boolean[][] | null {
  const bytes = new Uint8Array(text.length);
  for (let i = 0; i < text.length; i++) {
    const c = text.charCodeAt(i);
    if (c > 0xff) return null;
    bytes[i] = c;
  }
  if (bytes.length === 0 || bytes.length > 53) return null;

  // Version 3-L: size 29x29, 55 data codewords, 15 ECC codewords, 7 remainder bits.
  const size = 29;
  const dataCodewords = 55;
  const eccCodewords = 15;

  const bits: number[] = [];
  const pushBits = (val: number, len: number) => {
    for (let i = len - 1; i >= 0; i--) bits.push((val >>> i) & 1);
  };
  pushBits(0b0100, 4); // Byte mode
  pushBits(bytes.length, 8);
  for (const b of bytes) pushBits(b, 8);
  const maxBits = dataCodewords * 8;
  pushBits(0, Math.min(4, maxBits - bits.length));
  while (bits.length % 8 !== 0) bits.push(0);

  const data = new Uint8Array(dataCodewords);
  for (let i = 0; i < bits.length / 8; i++) {
    let v = 0;
    for (let b = 0; b < 8; b++) v = (v << 1) | bits[i * 8 + b];
    data[i] = v;
  }
  let padIdx = bits.length / 8;
  let padToggle = 0;
  while (padIdx < dataCodewords) {
    data[padIdx++] = padToggle === 0 ? 0xec : 0x11;
    padToggle ^= 1;
  }

  const ecc = rsComputeECC(data, eccCodewords);
  const fullBits: number[] = [];
  for (const b of data) for (let i = 7; i >= 0; i--) fullBits.push((b >>> i) & 1);
  for (const b of ecc) for (let i = 7; i >= 0; i--) fullBits.push((b >>> i) & 1);
  for (let i = 0; i < 7; i++) fullBits.push(0);

  const modules: number[][] = Array.from({ length: size }, () => Array(size).fill(-1));
  const isFunc: boolean[][] = Array.from({ length: size }, () => Array(size).fill(false));

  const setFunc = (x: number, y: number, val: number) => {
    modules[y][x] = val;
    isFunc[y][x] = true;
  };

  const drawFinder = (cx: number, cy: number) => {
    for (let dy = -4; dy <= 4; dy++) {
      for (let dx = -4; dx <= 4; dx++) {
        const x = cx + dx;
        const y = cy + dy;
        if (x < 0 || x >= size || y < 0 || y >= size) continue;
        const dist = Math.max(Math.abs(dx), Math.abs(dy));
        setFunc(x, y, dist === 2 || dist === 4 ? 0 : 1);
      }
    }
  };
  drawFinder(3, 3);
  drawFinder(size - 4, 3);
  drawFinder(3, size - 4);

  // Timing patterns
  for (let i = 8; i < size - 8; i++) {
    const bit = i % 2 === 0 ? 1 : 0;
    setFunc(i, 6, bit);
    setFunc(6, i, bit);
  }

  // Version 3 alignment pattern at (22, 22)
  for (let dy = -2; dy <= 2; dy++) {
    for (let dx = -2; dx <= 2; dx++) {
      const dist = Math.max(Math.abs(dx), Math.abs(dy));
      setFunc(22 + dx, 22 + dy, dist === 1 ? 0 : 1);
    }
  }

  // Dark module & reserve format info
  setFunc(8, size - 8, 1);
  for (let i = 0; i < 9; i++) {
    if (i !== 6) {
      isFunc[8][i] = true;
      isFunc[i][8] = true;
    }
  }
  for (let i = 0; i < 8; i++) {
    isFunc[8][size - 1 - i] = true;
    isFunc[size - 1 - i][8] = true;
  }

  // Place data bits in zig-zag
  let bitIdx = 0;
  let upward = true;
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5;
    for (let vert = 0; vert < size; vert++) {
      const y = upward ? size - 1 - vert : vert;
      for (let j = 0; j < 2; j++) {
        const x = right - j;
        if (!isFunc[y][x]) {
          modules[y][x] = bitIdx < fullBits.length ? fullBits[bitIdx++] : 0;
        }
      }
    }
    upward = !upward;
  }

  // Evaluate mask 0..7 and pick lowest penalty
  const applyMask = (mask: number): number[][] => {
    const out = modules.map((row) => row.slice());
    for (let y = 0; y < size; y++) {
      for (let x = 0; x < size; x++) {
        if (isFunc[y][x]) continue;
        let invert = false;
        switch (mask) {
          case 0: invert = (y + x) % 2 === 0; break;
          case 1: invert = y % 2 === 0; break;
          case 2: invert = x % 3 === 0; break;
          case 3: invert = (y + x) % 3 === 0; break;
          case 4: invert = (Math.floor(y / 2) + Math.floor(x / 3)) % 2 === 0; break;
          case 5: invert = ((y * x) % 2) + ((y * x) % 3) === 0; break;
          case 6: invert = (((y * x) % 2) + ((y * x) % 3)) % 2 === 0; break;
          case 7: invert = (((y + x) % 2) + ((y * x) % 3)) % 2 === 0; break;
        }
        if (invert) out[y][x] ^= 1;
      }
    }
    const fmt = FORMAT_BITS_L[mask];
    for (let i = 0; i <= 5; i++) out[8][i] = (fmt >>> i) & 1;
    out[8][7] = (fmt >>> 6) & 1;
    out[8][8] = (fmt >>> 7) & 1;
    out[7][8] = (fmt >>> 8) & 1;
    for (let i = 9; i < 15; i++) out[14 - i][8] = (fmt >>> i) & 1;
    for (let i = 0; i < 8; i++) out[8][size - 1 - i] = (fmt >>> i) & 1;
    for (let i = 8; i < 15; i++) out[size - 15 + i][8] = (fmt >>> i) & 1;
    return out;
  };

  const penalty = (m: number[][]): number => {
    let score = 0;
    for (let y = 0; y < size; y++) {
      let run = 1;
      for (let x = 1; x < size; x++) {
        if (m[y][x] === m[y][x - 1]) {
          run++;
          if (run === 5) score += 3;
          else if (run > 5) score++;
        } else {
          run = 1;
        }
      }
    }
    for (let x = 0; x < size; x++) {
      let run = 1;
      for (let y = 1; y < size; y++) {
        if (m[y][x] === m[y - 1][x]) {
          run++;
          if (run === 5) score += 3;
          else if (run > 5) score++;
        } else {
          run = 1;
        }
      }
    }
    return score;
  };

  let bestMask = 0;
  let bestGrid = applyMask(0);
  let bestScore = penalty(bestGrid);
  for (let mask = 1; mask < 8; mask++) {
    const grid = applyMask(mask);
    const sc = penalty(grid);
    if (sc < bestScore) {
      bestScore = sc;
      bestGrid = grid;
      bestMask = mask;
    }
  }
  void bestMask;
  return bestGrid.map((row) => row.map((v) => v === 1));
}
