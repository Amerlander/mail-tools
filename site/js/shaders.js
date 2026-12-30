// All shaders of the film. One scene pass (light, shadow, fog), then ambient occlusion, depth of field and the finish.
// The opening film of the program uses them too and changes some (packages/ui/public/auftaktfilm.js).

export const HEAD = `#version 300 es
precision highp float;
precision highp int;
`

const LIGHT = `
uniform vec3 uEye, uSun, uSunCol, uSky, uGround, uFogCol, uBand;
uniform float uFog, uCookie, uBias, uSoft, uBandZ;
uniform vec4 uClear; uniform vec3 uClearHow; uniform vec2 uRes; uniform float uBar; // where the page has text, how much gives way to it, and from what distance on
uniform mat4 uShadowM;
uniform highp sampler2DShadow uShadow;
float ign(vec2 p) { return fract(52.9829189 * fract(dot(p, vec2(.06711056, .00583715)))); }
float hash(vec2 p) { vec3 q = fract(vec3(p.xyx) * .1031); q += dot(q, q.yzx + 33.33); return fract((q.x + q.y) * q.z); }
float noise(vec2 p) { vec2 i = floor(p), f = fract(p); f = f * f * (3. - 2. * f);
  return mix(mix(hash(i), hash(i + vec2(1, 0)), f.x), mix(hash(i + vec2(0, 1)), hash(i + vec2(1, 1)), f.x), f.y); }
const vec2 DISC[7] = vec2[7](vec2(0, 0), vec2(.52, .31), vec2(-.38, .58), vec2(-.66, -.24), vec2(.05, -.71), vec2(.83, -.42), vec2(.24, .93));
float shadowAt(vec3 w, vec3 n) {
  vec3 c = (uShadowM * vec4(w + n * uBias, 1)).xyz * .5 + .5;
  if (any(lessThan(c, vec3(.002))) || any(greaterThan(c, vec3(.998)))) return 1.;
  float a = ign(gl_FragCoord.xy) * 6.2832, s = 0.;
  mat2 r = mat2(cos(a), sin(a), -sin(a), cos(a));
  for (int i = 0; i < 7; i++) s += texture(uShadow, vec3(c.xy + r * DISC[i] * uSoft, c.z - .0004));
  vec2 e = abs(c.xy - .5) * 2.;
  return mix(s / 7., 1., smoothstep(.85, 1., max(e.x, e.y)));
}
// morning light through a window that is not in the picture
float cookie(vec3 w) {
  vec3 x = normalize(cross(vec3(0, 1, 0), uSun)), y = cross(uSun, x);
  vec2 p = vec2(dot(w, x), dot(w, y)) - vec2(-1.2, 2.4);
  vec2 g = abs(fract(p / vec2(3.5, 3.1)) - .5) * vec2(3.5, 3.1);
  float bars = smoothstep(1.62, 1.44, g.x) * smoothstep(1.44, 1.24, g.y);
  float frame = smoothstep(7.4, 6.6, abs(p.x)) * smoothstep(6.7, 5.9, abs(p.y));
  return mix(1., mix(.3, 1.06, bars * frame), uCookie);
}
vec3 lit(vec3 albedo, vec3 n, vec3 w, float ao, float thin) {
  float d = dot(n, uSun), sh = shadowAt(w, n * sign(d + .0001)) * cookie(w);
  vec3 hemi = mix(uGround, uSky, n.y * .5 + .5) * ao;
  return albedo * (uSunCol * sh * (max(d, 0.) + thin * max(-d, 0.)) + hemi);
}
vec3 fogged(vec3 c, vec3 w) {
  float d = distance(w, uEye) * uFog;
  c += uBand * exp(-pow((w.z - uBandZ) / 2.2, 2.));
  vec2 q = max(abs(gl_FragCoord.xy / uRes - uClear.xy) - uClear.zw, 0.) * vec2(uRes.x / uRes.y, 1.);
  float room = uClearHow.x * smoothstep(uClearHow.z, 0., length(q)) * smoothstep(uClearHow.y - .5, uClearHow.y + 2.5, distance(w, uEye));
  room = max(room, uBar * smoothstep(.155, .035, 1. - gl_FragCoord.y / uRes.y));
  return mix(uFogCol, c, exp(-d * d) * (1. - room));
}
`

export const QUAT = `
vec3 rot(vec4 q, vec3 v) { vec3 t = 2. * cross(q.xyz, v); return v + q.w * t + cross(q.xyz, t); }
vec4 qmul(vec4 a, vec4 b) { return vec4(a.w * b.xyz + b.w * a.xyz + cross(a.xyz, b.xyz), a.w * b.w - dot(a.xyz, b.xyz)); }
vec4 turn(vec3 a, float r) { return vec4(a * sin(r * .5), cos(r * .5)); }
vec4 qmix(vec4 a, vec4 b, float t) { if (dot(a, b) < 0.) b = -b; return normalize(mix(a, b, t)); }
`

// The letters of the inbox: falling, then a wall around the camera, then streams into the shelf. All of it happens here, from a
// few numbers per letter, so that nothing is uploaded per frame and scrolling back plays it backwards.
export const STORM_VS = HEAD + `
layout(location=0) in vec3 aP; layout(location=1) in vec3 aN; layout(location=2) in vec2 aUV; layout(location=3) in float aFace;
layout(location=4) in vec4 i0; // place in the storm, seed
layout(location=5) in vec4 i1; // axis of tumbling, speed
layout(location=6) in vec4 i2; // angle and height on the wall, distance from its middle, folder
layout(location=7) in vec4 i3; // place in the shelf, yaw there
layout(location=8) in vec2 i4; // turn in the stream, cell of the texture
uniform mat4 uVP; uniform float uTime, uWall, uScan, uSort, uFall, uCast; uniform vec3 uCentre, uRayO, uRayD, uColors[6]; uniform vec4 uHole; uniform float uPush;
out vec3 vN, vW, vCol; out vec2 vUV; flat out float vFace, vCell, vFolder; out float vTint, vStamp, vAo;
${QUAT}
void main() {
  float seed = i0.w, sp = i1.w;
  // storm
  vec3 a = i0.xyz; a.y = mod(a.y - uFall * (.55 + sp), 34.) - 9.;
  a.x += sin(uTime * .35 * sp + seed * 40.) * .9; a.z += cos(uTime * .27 * sp + seed * 70.) * .7;
  vec4 qa = turn(i1.xyz, seed * 6.283 + uTime * (.22 + sp * .5));
  // whoever moves the pointer through them makes wind
  vec3 rel = a - uRayO; vec3 off = rel - uRayD * dot(rel, uRayD); float od = length(off);
  float push = uPush * exp(-od * od / 7.) * (1. - uWall);
  a += off / max(od, .2) * push * 2.4; qa = qmul(turn(normalize(cross(uRayD, off) + .001), push * 1.6), qa);
  // wall
  float th = i2.x, R = 23.;
  vec2 h = (vec2(th * R, i2.y) - uHole.xy) / uHole.zw;
  float away = smoothstep(1.02, .98, max(abs(h.x), abs(h.y)));
  vec3 b = uCentre + vec3(sin(th), 0, -cos(th)) * (R + away * 6.) + vec3(0, i2.y, 0);
  b += vec3(0, sin(uTime * .8 + th * 9. + i2.y) * .05, 0);
  vec4 qb = turn(vec3(0, 1, 0), -th);
  float w = clamp(uWall * 1.9 - .9 * clamp(i2.z / 24., 0., 1.), 0., 1.); w = 1. - pow(1. - w, 3.);
  // shelf
  vec3 c = i3.xyz; vec4 qc = qmul(turn(vec3(0, 1, 0), i3.w), turn(vec3(1, 0, 0), -1.5708));
  float s = clamp((uSort - i4.x * .72) / .28, 0., 1.);
  float e = s * s * (3. - 2. * s);
  vec3 p0 = mix(a, b, w);
  vec3 c1 = p0 + vec3(-p0.x * .45 + sin(seed * 50.) * 3., 2. + seed * 4., 1. + seed * 3.);
  vec3 c2 = vec3(c.x * 1.02 + sin(seed * 90.) * .5, c.y + .25, 8. + seed * 3.);
  float u = 1. - e;
  vec3 p = u * u * u * p0 + 3. * u * u * e * c1 + 3. * u * e * e * c2 + e * e * e * c;
  vec4 q = qmix(qa, qb, w);
  q = qmix(q, qc, smoothstep(.25, .85, e));
  float air = sin(e * 3.14159);
  q = qmul(q, turn(normalize(i1.xyz + vec3(0, 0, .5)), air * (seed - .5) * 3.4));
  float loose = (1. - w * .85) * (1. - e) + air * .7;
  vec3 l = aP * (1. - away * w * (1. - smoothstep(0., .3, e))); float bend = (seed - .5) * .22 * loose; l.z += bend * l.x * l.x;
  vec3 n = aN; n.x -= 2. * bend * l.x * sign(aN.z) * abs(aN.z);
  vec3 wp = rot(q, l) + p;
  vN = rot(q, normalize(n)); vW = wp; vUV = aUV; vFace = aFace; vCell = i4.y; vFolder = i2.w; vCol = uColors[int(i2.w)];
  float scan = clamp(uScan * 1.8 - .8 * clamp(i2.z / 22., 0., 1.), 0., 1.);
  vStamp = scan; vTint = smoothstep(.3, .9, scan);
  vAo = mix(1., .55 + .45 * smoothstep(-1.4, 1.3, wp.z), e);
  gl_Position = uVP * vec4(wp, 1);
  if (uCast > .5 && p.z > 27.) gl_Position = vec4(2, 2, 2, 1); // what is behind the camera throws no shadow into the picture
}`

// The copies in the archive: they arrive over the camera's shoulder and stand in rows, a tray for every year.
export const ARCHIVE_VS = HEAD + `
layout(location=0) in vec3 aP; layout(location=1) in vec3 aN; layout(location=2) in vec2 aUV; layout(location=3) in float aFace;
layout(location=4) in vec4 i0; // place in the tray, seed
layout(location=5) in vec4 i1; // lean, folder (-1 none), cell, wait
layout(location=6) in float iHit; // risen, because the search found it
uniform mat4 uVP; uniform float uTime, uFill, uWave, uDim; uniform vec3 uColors[6], uFrom[7]; // where the originals of a folder lie, last the inbox
out vec3 vN, vW, vCol; out vec2 vUV; flat out float vFace, vCell, vFolder; out float vTint, vStamp, vAo, vHit, vDim;
${QUAT}
void main() {
  float seed = i0.w; vec3 b = i0.xyz;
  // uFill is how far down the aisle the letters have come
  float s = clamp((b.z - uFill) / 46. - i1.w * .45, 0., 1.);
  float e = mix(s * s * (3. - 2. * s), 1. - pow(1. - s, 2.), .35);
  // each comes off its original in the shelf, forward and up, over the top and down into its year
  float r1 = fract(seed * 17.3), r2 = fract(seed * 31.7);
  vec3 a = uFrom[i1.y < -.5 ? 6 : int(i1.y)] + vec3((seed - .5) * (i1.y < -.5 ? 1. : 2.4), r1 * 1.7, 0);
  vec3 m1 = a + vec3((r2 - .5) * 3., 10. + r1 * 3., 6. + r2 * 3.), m2 = vec3(b.x * .9, b.y + 9. + r2 * 5., max(b.z + 9., -34.));
  float u = 1. - e;
  vec3 p = u * u * u * a + 3. * u * u * e * m1 + 3. * u * e * e * m2 + e * e * e * b;
  // only some are seen in the air, so that the shelf stays in sight; the others come up in their tray
  if (fract(seed * 53.9) > .13) { p = b - vec3(0, 1.4 * (1. - smoothstep(.75, 1., s)), 0); u = 0.; }
  float bump = exp(-pow((b.z - uWave) / 1.5, 2.));
  p.y += bump * .42 + iHit * 1.75; p.z += iHit * .5;
  vec4 q = turn(vec3(1, 0, 0), i1.x * (1. - iHit * 1.35));
  q = qmul(q, turn(vec3(0, 1, 0), iHit * sin(uTime * .9 + seed * 20.) * .07 + (seed - .5) * .05));
  q = qmul(turn(normalize(vec3(1, seed - .5, seed * .6)), smoothstep(0., .25, e) * u * (3.2 + seed * 5.)), q);
  vec3 wp = rot(q, aP * (1. + iHit * .12)) + p;
  vN = rot(q, aN); vW = wp; vUV = aUV; vFace = aFace; vCell = i1.z; vFolder = i1.y;
  vCol = i1.y < -.5 ? vec3(.78, .77, .74) : uColors[int(max(i1.y, 0.))];
  vStamp = i1.y < -.5 ? 0. : 1.; vTint = .9; vHit = iHit; vDim = uDim * (1. - iHit);
  vAo = mix(.32, 1., smoothstep(-.56, .56, aP.y)) + iHit;
  vAo = mix(1., min(vAo, 1.), e);
  gl_Position = uVP * vec4(wp, 1);
  if (s <= 0.) gl_Position = vec4(2, 2, 2, 1);
}`

export const LETTER_FS = (archive) => HEAD + LIGHT + `
in vec3 vN, vW, vCol; in vec2 vUV; flat in float vFace, vCell, vFolder; in float vTint, vStamp, vAo;
${archive ? 'in float vHit, vDim;' : ''}
uniform sampler2D uAtlas; uniform vec3 uMark; layout(location=0) out vec4 o;
const vec2 SIZE = vec2(1.7, 1.12);
void main() {
  vec3 n = normalize(vN), paper = vec3(.90, .895, .87);
  vec3 col = mix(paper, mix(paper, vCol, .26), vTint);
  ${archive ? 'col = mix(col, uMark, vHit);' : ''}
  float grain = noise(vUV * SIZE * 90.) - .5, fine = clamp(1.5 - fwidth(vUV.x) * 160., 0., 1.);
  col *= 1. + grain * .05 * fine;
  if (vFace < .5) {
    float row = floor(vCell / 8.), cx = vCell - row * 8.;
    float ink = texture(uAtlas, (vec2(cx, row) + vec2(vUV.x, 1. - vUV.y)) / vec2(8, 9)).r;
    // the stamp of the folder, pressed on when a rule has recognised the mail
    float pop = 1. + .9 * pow(1. - vStamp, 2.);
    vec2 s = (vUV - vec2(.868, .735)) * SIZE / pop, hs = vec2(.145, .18);
    vec2 d = abs(s) - hs; float px = fwidth(s.x) + .0005;
    float teeth = .012 * (.5 + .5 * cos((abs(d.x) < abs(d.y) ? s.x : s.y) * 125.));
    float edge = max(d.x, d.y) + teeth * clamp(1.4 - px * 60., 0., 1.);
    float on = smoothstep(px, -px, edge) * smoothstep(.0, .35, vStamp);
    float field = smoothstep(px, -px, max(d.x, d.y) + .026);
    vec2 iu = s / (hs.y * 1.75) * vec2(1, -1) + .5; float icon = 0.;
    if (vFolder > -.5 && all(greaterThan(iu, vec2(0))) && all(lessThan(iu, vec2(1))))
      icon = textureGrad(uAtlas, (vec2(vFolder, 8.) + vec2(iu.x * .6667, iu.y)) / vec2(8, 9), dFdx(vUV) * .3, dFdy(vUV) * .3).r;
    col = mix(col, vec3(.022, .024, .026), ink * .92);
    col = mix(col, mix(vec3(.93), mix(vCol, vec3(.95), icon), field), on);
  } else if (vFace < 1.5) {
    vec2 q = vec2(abs(vUV.x - .5), vUV.y); float px = fwidth(vUV.y) + .001;
    float flap = q.y - (.43 + q.x * 1.14), side = q.y - (.47 - q.x * .94);
    col *= 1. - .30 * smoothstep(px + .035, 0., -flap) * step(flap, 0.) - .10 * smoothstep(px * 1.5, 0., abs(side)) * step(flap, 0.);
  } else {
    col = mix(col, mix(paper, vCol, .62), vTint * .9) * (.93 + .12 * hash(vec2(vCell, vFolder)));
  }
  vec3 c = lit(col, n, vW, vAo, .34);
  ${archive ? 'c = mix(c, c * .16, vDim); c += uMark * vHit * .34;' : ''}
  o = vec4(fogged(c, vW), 1);
}`

// Whatever stands still: ground, shelf, trays, and the tile of the last scene.
export const SOLID_VS = HEAD + `
layout(location=0) in vec3 aP; layout(location=1) in vec3 aN; layout(location=2) in vec4 aC; layout(location=3) in float aKind;
uniform mat4 uVP, uModel; out vec3 vN, vW; out vec4 vC; flat out float vKind;
void main() { vec4 w = uModel * vec4(aP, 1); vW = w.xyz; vN = mat3(uModel) * aN; vC = aC; vKind = aKind; gl_Position = uVP * w; }`
export const SOLID_FS = HEAD + LIGHT + `
in vec3 vN, vW; in vec4 vC; flat in float vKind; uniform vec3 uFloor; uniform float uFloorOn; layout(location=0) out vec4 o;
void main() {
  vec3 n = normalize(vN), col = vC.rgb;
  if (vKind > .5 && vKind < 1.5) {
    if (uFloorOn < .01) discard;
    col = uFloor; vec3 c = lit(col, n, vW, 1., 0.);
    o = vec4(mix(uFogCol, fogged(c, vW), uFloorOn), 1); return;
  }
  vec3 c = lit(col, n, vW, vC.a, 0.);
  if (vKind > 1.5) { // lacquer
    vec3 v = normalize(uEye - vW), h = normalize(v + uSun);
    float f = .04 + .96 * pow(1. - max(dot(n, v), 0.), 5.);
    vec3 r = reflect(-v, n);
    c += uSunCol * pow(max(dot(n, h), 0.), 90.) * 1.3 + mix(uGround, uSky, smoothstep(-.2, .7, r.y)) * f * 1.4;
  }
  o = vec4(fogged(c, vW), 1);
}`

export const LABEL_VS = HEAD + `
layout(location=0) in vec3 aP; layout(location=1) in vec2 aUV; layout(location=2) in vec4 aC;
uniform mat4 uVP; out vec2 vUV; out vec3 vW; out vec4 vC;
void main() { vUV = aUV; vW = aP; vC = aC; gl_Position = uVP * vec4(aP, 1); gl_Position.z -= .0006 * gl_Position.w; }`
export const LABEL_FS = HEAD + LIGHT + `
in vec2 vUV; in vec3 vW; in vec4 vC; uniform sampler2D uAtlas; uniform float uAlpha; layout(location=0) out vec4 o;
void main() { float a = texture(uAtlas, vUV).r * uAlpha * vC.a; if (a < .004) discard;
  vec3 c = vC.rgb * (uSunCol * .55 + uSky); float d = distance(vW, uEye) * uFog; o = vec4(fogged(c, vW), a * exp(-d * d * .5)); }`

// The envelope the film follows, and the sheets of paper in it.
export const PAPER_VS = HEAD + `
layout(location=0) in vec3 aP; layout(location=1) in vec3 aN; layout(location=2) in vec2 aUV;
uniform mat4 uVP, uModel; out vec3 vN, vW; out vec2 vUV;
void main() { vec4 w = uModel * vec4(aP, 1); vW = w.xyz; vN = mat3(uModel) * aN; vUV = aUV; gl_Position = uVP * w; }`
export const PAPER_FS = HEAD + LIGHT + `
in vec3 vN, vW; in vec2 vUV; uniform int uPart; uniform vec3 uPaper, uLining, uMark; uniform sampler2D uAtlas, uSheet;
uniform float uCell, uGlow, uClosed, uIcon; uniform vec4 uMarkBox, uLines; uniform vec3 uType; layout(location=0) out vec4 o;
void main() {
  bool front = gl_FrontFacing; vec3 n = normalize(vN) * (front ? 1. : -1.), col = uPaper; float ao = 1.;
  float fine = clamp(1.5 - fwidth(vUV.x) * 120., 0., 1.);
  col *= 1. + (noise(vUV * vec2(150., 100.)) - .5) * .045 * fine;
  if (uPart == 0) { // the side with the address, lining inside
    if (front) {
      float row = floor(uCell / 8.), cx = uCell - row * 8.;
      if (uCell >= 0.) col = mix(col, vec3(.02, .022, .024), .94 * pow(texture(uAtlas, (vec2(cx, row) + vec2(vUV.x, 1. - vUV.y)) / vec2(8, 9)).r, .6));
    } else {
      vec2 g = abs(fract(vUV * vec2(24., 16.) + vec2(0, floor(vUV.x * 24.) * .5)) - .5);
      col = uLining * (1. + .55 * smoothstep(.2, .14, length(g))); ao = .55 + .45 * vUV.y;
    }
  } else if (uPart == 1) { // the pocket: side and bottom flaps
    vec2 q = vec2(abs(vUV.x - .5), vUV.y); float px = fwidth(vUV.y) + .001;
    float seam = q.y - (.47 - q.x * .94);
    float lid = q.y - (.38 + q.x * 1.24);
    if (front) col *= 1. - .34 * uClosed * smoothstep(-.09, 0., lid);
    if (front) col *= 1. - .16 * smoothstep(px * 1.6, 0., abs(seam)) - .07 * smoothstep(.05, 0., seam) * step(0., seam);
    else col = uLining;
  } else if (uPart == 2) {
    float lid = (vUV.y - (-.12 + abs(vUV.x - .5) * 1.24)) * .628, px = fwidth(lid) + .001;
    if (!front) col = uLining * .96;
    else { col *= 1. + .05 * smoothstep(.05, .0, lid); col = mix(col, vec3(.0109, .0116, .0123), uIcon * smoothstep(.075 + px, .075 - px, abs(lid - .02))); }
  }
  else if (front) { // a written sheet
    col = vec3(.93, .925, .905) * (1. + (noise(vUV * vec2(300., 420.)) - .5) * .03 * fine);
    vec2 t = vec2(vUV.x, 1. - vUV.y);
    vec2 m = (t - uMarkBox.xy) / uMarkBox.zw;
    if (uMarkBox.z > 0. && m.y > 0. && m.y < 1. && m.x > 0. && m.x < uType.z) col = mix(col, uMark, .95);
    float ink = texture(uSheet, t).r, line = floor((t.y - uLines.x) / uLines.y), at = floor(uType.x);
    float x = (t.x - uLines.z) / (uLines.w - uLines.z);
    float show = line < 0. ? 1. : line < at ? 1. : line == at ? step(x, fract(uType.x)) : 0.;
    col = mix(col, vec3(.02, .022, .024), ink * show * .93);
    float ly = (t.y - uLines.x) / uLines.y - at;
    if (uType.y > 0. && ly > .1 && ly < .82 && abs(x - fract(uType.x) - .012) < .004) col = vec3(.03, .22, .14);
  } else col = vec3(.86, .855, .835);
  vec3 c = lit(col, n, vW, ao, uPart == 3 ? .4 : .28);
  o = vec4(fogged(c + col * uGlow, vW), 1);
}`

export const DEPTH_FS = HEAD + `void main() {}`

export const SCREEN_VS = HEAD + `out vec2 vUV; void main() { vec2 p = vec2((gl_VertexID << 1) & 2, gl_VertexID & 2); vUV = p; gl_Position = vec4(p * 2. - 1., 0, 1); }`

const DEPTH = `uniform highp sampler2D uDepth; const float N = .3, F = 420.;
float eyeZ(float d) { return 2. * N * F / (F + N - (d * 2. - 1.) * (F - N)); }`

export const AO_FS = HEAD + DEPTH + `
in vec2 vUV; uniform vec4 uLens; uniform vec2 uPx; out vec4 o; // uLens: 1/P00, 1/P11, shift
vec3 at(vec2 uv) { float z = eyeZ(textureLod(uDepth, uv, 0.).r); return vec3(((uv * 2. - 1.) - uLens.zw) * uLens.xy * z, -z); }
void main() {
  vec3 p = at(vUV); if (-p.z > 90.) { o = vec4(1); return; }
  vec3 dx = at(vUV + vec2(uPx.x, 0)) - p, dx2 = p - at(vUV - vec2(uPx.x, 0)), dy = at(vUV + vec2(0, uPx.y)) - p, dy2 = p - at(vUV - vec2(0, uPx.y));
  vec3 n = normalize(cross(abs(dx.z) < abs(dx2.z) ? dx : dx2, abs(dy.z) < abs(dy2.z) ? dy : dy2));
  ivec2 k = ivec2(gl_FragCoord.xy) & 3; float a = float((k.x * 5 + k.y * 7 + (k.x ^ k.y) * 4) & 15) / 16. * 6.2832, s = 0.;
  float R = .85, r = min(R / (uLens.y * -p.z) * .5, .12);
  for (int i = 0; i < 9; i++) {
    float t = (float(i) + .6) / 9., g = a + float(i) * 2.39996;
    vec3 v = at(vUV + vec2(cos(g) * uPx.x / uPx.y, sin(g)) * r * t) - p;
    float d2 = dot(v, v); s += max(dot(v, n) - .02 - .002 * -p.z, 0.) / (d2 + .05) * smoothstep(R * R * 1.6, 0., d2);
  }
  o = vec4(clamp(1. - s * .34, 0., 1.), 0, 0, 1);
}`

export const AO_BLUR_FS = HEAD + `
uniform sampler2D uAo; out vec4 o;
void main() { ivec2 p = ivec2(gl_FragCoord.xy), m = textureSize(uAo, 0) - 1; float s = 0.;
  for (int i = 0; i < 16; i++) s += texelFetch(uAo, clamp(p + ivec2(i & 3, i >> 2) - 2, ivec2(0), m), 0).r; o = vec4(s / 16.); }`

// half size, with the blur circle in alpha (negative in front of the focus)
export const HALF_FS = HEAD + DEPTH + `
in vec2 vUV; uniform sampler2D uColor; uniform vec3 uFocus; out vec4 o;
void main() { float z = eyeZ(textureLod(uDepth, vUV, 0.).r); o = vec4(textureLod(uColor, vUV, 0.).rgb, clamp((1. / uFocus.x - 1. / z) * uFocus.y, -uFocus.z, uFocus.z)); }`
export const BLUR_FS = HEAD + `
in vec2 vUV; uniform sampler2D uHalf; uniform vec2 uPx; uniform float uMax; out vec4 o;
void main() {
  vec4 c = textureLod(uHalf, vUV, 0.); float cc = abs(c.a), tot = 1., big = cc; vec3 acc = c.rgb;
  float a = fract(52.9829189 * fract(dot(gl_FragCoord.xy, vec2(.06711056, .00583715)))) * 6.2832;
  for (int i = 1; i <= 26; i++) {
    float r = sqrt(float(i) / 26.) * uMax; a += 2.39996;
    vec4 s = textureLod(uHalf, vUV + vec2(cos(a), sin(a)) * r * uPx, 0.);
    float sc = abs(s.a); if (s.a > c.a) sc = min(sc, cc * 2.);
    float m = smoothstep(r - 1., r + 1., sc);
    acc += mix(acc / tot, s.rgb, m); tot += 1.; if (s.a < 0.) big = max(big, sc * m);
  }
  o = vec4(acc / tot, big);
}`

export const FINISH_FS = HEAD + DEPTH + `
in vec2 vUV; uniform sampler2D uColor, uBlur, uAo; uniform float uUseAo, uUseBlur, uTime, uVignette, uExposure; out vec4 o;
float hash(vec2 p) { vec3 q = fract(vec3(p.xyx) * .1031); q += dot(q, q.yzx + 33.33); return fract((q.x + q.y) * q.z); }
vec3 neutral(vec3 c) { // Khronos PBR Neutral: keeps the colours of folders what they are
  float x = min(c.r, min(c.g, c.b)), off = x < .08 ? x - 6.25 * x * x : .04; c -= off;
  float p = max(c.r, max(c.g, c.b)); if (p < .76) return c;
  float d = .24, np = 1. - d * d / (p + d - .76); c *= np / p; float g = 1. - 1. / (.15 * (p - np) + 1.); return mix(c, vec3(np), g);
}
void main() {
  vec3 c = textureLod(uColor, vUV, 0.).rgb;
  if (uUseAo > 0.) { c *= mix(1., texture(uAo, vUV).r, uUseAo); }
  if (uUseBlur > 0.) { vec4 b = texture(uBlur, vUV); c = mix(c, b.rgb, smoothstep(.35, 1.4, b.a)); }
  vec2 v = vUV - .5; c *= uExposure * (1. - uVignette * dot(v, v));
  c = neutral(c);
  c = mix(c * 12.92, 1.055 * pow(max(c, vec3(0)), vec3(1. / 2.4)) - .055, step(.0031308, c));
  o = vec4(c + (hash(gl_FragCoord.xy + fract(uTime) * 61.) - .5) * .018, 1);
}`

// Headlines of the page as part of the scene: letters pass in front of them and behind them.
export const TITLE_VS = HEAD + `uniform vec4 uBox; out vec2 vUV, vS; void main() { vec2 p = vec2(gl_VertexID & 1, gl_VertexID >> 1); vUV = p; vec2 q = mix(uBox.xy, uBox.zw, p); vS = q * .5 + .5; gl_Position = vec4(q, 0, 1); }`
export const TITLE_FS = HEAD + DEPTH + `
in vec2 vUV, vS; uniform sampler2D uText; uniform vec3 uInk; uniform vec2 uPx; uniform float uZ, uShow, uLines, uGone; out vec4 o;
void main() {
  float line = floor(vUV.y * uLines), f = fract(vUV.y * uLines);
  float t = clamp(uShow * (1. + .22 * (uLines - 1.)) - line * .22, 0., 1.); t = 1. - pow(1. - t, 4.);
  vec2 uv = vec2(vUV.x, (line + f - (1. - t) * 1.05) / uLines);
  if (uv.y * uLines < line) discard;
  float a = texture(uText, uv).r, s = 0.;
  for (int i = 0; i < 4; i++) s += smoothstep(-.35, .35, eyeZ(textureLod(uDepth, vS + (vec2(i & 1, i >> 1) - .5) * uPx, 0.).r) - uZ);
  o = vec4(uInk, 1) * a * s * .25 * (1. - uGone);
}`
