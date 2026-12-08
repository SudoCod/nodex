// Connections between devices: cables for wired links, radio waves for
// Wi-Fi, dashed lines when the link type is unknown, and beams for the
// gateway's uplink to the internet.
import * as THREE from "three";
import { colors } from "../theme";

export interface Link {
  object: THREE.Object3D;
  update(t: number): void;
  setActive(active: boolean): void;
  setHighlight(on: boolean): void;
  dispose(): void;
}

const packetGeo = new THREE.SphereGeometry(0.075, 12, 8);

/** Glowing dots that travel along a curve. */
class Packets {
  readonly group = new THREE.Group();
  private readonly dots: { mesh: THREE.Mesh; offset: number; reverse: boolean }[] = [];
  private readonly mat: THREE.MeshBasicMaterial;
  constructor(private readonly curve: THREE.Curve<THREE.Vector3>, color: number, count: number, private speed: number, scale = 1) {
    this.mat = new THREE.MeshBasicMaterial({ color, toneMapped: false });
    this.mat.color.multiplyScalar(1.6);
    for (let i = 0; i < count; i++) {
      const mesh = new THREE.Mesh(packetGeo, this.mat);
      mesh.scale.setScalar(scale);
      this.group.add(mesh);
      this.dots.push({ mesh, offset: i / count + Math.random() * 0.1, reverse: i % 2 === 1 });
    }
  }
  update(t: number) {
    for (const d of this.dots) {
      let p = (t * this.speed + d.offset) % 1;
      if (d.reverse) p = 1 - p;
      this.curve.getPointAt(p, d.mesh.position);
    }
  }
  dispose() {
    this.mat.dispose();
  }
}

/** A cable lying on the platform, rising into the ports at both ends. */
export function cable(from: THREE.Vector3, to: THREE.Vector3, floorY: number): Link {
  const dir = new THREE.Vector3().subVectors(to, from).setY(0);
  const len = dir.length();
  dir.normalize();
  const side = new THREE.Vector3(-dir.z, 0, dir.x);
  const wobble = (Math.random() - 0.5) * Math.min(1.2, len * 0.12);
  const at = (d: number, y: number, s = 0) =>
    new THREE.Vector3(from.x + dir.x * d + side.x * s, y, from.z + dir.z * d + side.z * s);
  const curve = new THREE.CatmullRomCurve3([
    at(0.75, from.y),
    at(1.05, floorY + 0.05),
    at(len * 0.5, floorY + 0.05, wobble),
    at(len - 0.95, floorY + 0.05),
    new THREE.Vector3(to.x - dir.x * 0.7, to.y, to.z - dir.z * 0.7),
  ], false, "catmullrom", 0.3);

  const geo = new THREE.TubeGeometry(curve, Math.max(24, Math.round(len * 6)), 0.045, 8, false);
  const mat = new THREE.MeshStandardMaterial({
    color: 0x1b2130, roughness: 0.55, metalness: 0.2, emissive: colors.wired, emissiveIntensity: 0.18,
  });
  const tube = new THREE.Mesh(geo, mat);
  tube.castShadow = true;
  const packets = new Packets(curve, colors.wired, Math.max(2, Math.round(len / 3)), 0.12);
  const group = new THREE.Group();
  group.add(tube, packets.group);
  let highlight = false;
  let active = true;
  const apply = () => {
    mat.emissiveIntensity = !active ? 0.03 : highlight ? 0.8 : 0.12;
    packets.group.visible = active;
  };
  return {
    object: group,
    update: (t) => active && packets.update(t),
    setActive: (a) => { active = a; apply(); },
    setHighlight: (h) => { highlight = h; apply(); },
    dispose: () => { geo.dispose(); mat.dispose(); packets.dispose(); },
  };
}

const waveVertex = /* glsl */ `
  varying vec2 vUv;
  void main() {
    vUv = uv;
    gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
  }
`;
const waveFragment = /* glsl */ `
  uniform float uTime;
  uniform float uLength;
  uniform float uOpacity;
  uniform vec3 uColor;
  varying vec2 vUv;
  void main() {
    float across = vUv.y * 2.0 - 1.0;
    // Bend each band into an arc so the waves look like ")))".
    float bend = across * across * 0.55;
    float waves = max(2.0, uLength / 1.1);
    float f = fract(vUv.x * waves - bend - uTime * 0.9);
    float band = smoothstep(0.0, 0.06, f) * (1.0 - smoothstep(0.1, 0.32, f));
    float sides = 1.0 - smoothstep(0.45, 1.0, abs(across));
    float ends = smoothstep(0.0, 0.06, vUv.x) * (1.0 - smoothstep(0.88, 1.0, vUv.x));
    float spine = (1.0 - smoothstep(0.0, 0.04, abs(across))) * 0.12;
    float a = (band * sides * 0.8 + spine) * ends * uOpacity;
    gl_FragColor = vec4(uColor * 1.2, a);
  }
`;

/** Radio waves travelling from the access point to a wireless device. */
export function wifi(from: THREE.Vector3, to: THREE.Vector3): Link {
  const dir = new THREE.Vector3().subVectors(to, from);
  const len = dir.length();
  dir.normalize();
  // Lay the ribbon as flat as possible so it reads from above.
  let side = new THREE.Vector3().crossVectors(dir, new THREE.Vector3(0, 1, 0));
  if (side.lengthSq() < 1e-4) side = new THREE.Vector3(1, 0, 0);
  side.normalize();
  const near = 0.15;
  const far = 0.65;
  const positions = new Float32Array([
    ...from.clone().addScaledVector(side, -near).toArray(),
    ...from.clone().addScaledVector(side, near).toArray(),
    ...to.clone().addScaledVector(side, -far).toArray(),
    ...to.clone().addScaledVector(side, far).toArray(),
  ]);
  const geo = new THREE.BufferGeometry();
  geo.setAttribute("position", new THREE.BufferAttribute(positions, 3));
  geo.setAttribute("uv", new THREE.BufferAttribute(new Float32Array([0, 0, 0, 1, 1, 0, 1, 1]), 2));
  geo.setIndex([0, 2, 1, 1, 2, 3]);

  const mat = new THREE.ShaderMaterial({
    vertexShader: waveVertex,
    fragmentShader: waveFragment,
    uniforms: {
      uTime: { value: 0 },
      uLength: { value: len },
      uOpacity: { value: 0.8 },
      uColor: { value: new THREE.Color(colors.wifi) },
    },
    transparent: true,
    depthWrite: false,
    side: THREE.DoubleSide,
    blending: THREE.AdditiveBlending,
  });
  const mesh = new THREE.Mesh(geo, mat);
  mesh.renderOrder = 2;
  const phase = Math.random() * 10;
  let active = true;
  let highlight = false;
  const apply = () => {
    mat.uniforms.uOpacity.value = !active ? 0.1 : highlight ? 1.6 : 0.8;
  };
  return {
    object: mesh,
    update: (t) => { if (active) mat.uniforms.uTime.value = t + phase; },
    setActive: (a) => { active = a; apply(); },
    setHighlight: (h) => { highlight = h; apply(); },
    dispose: () => { geo.dispose(); mat.dispose(); },
  };
}

/** A faint dashed line for devices whose connection type is unknown. */
export function unknownLink(from: THREE.Vector3, to: THREE.Vector3): Link {
  const geo = new THREE.BufferGeometry().setFromPoints([from, to]);
  const mat = new THREE.LineDashedMaterial({
    color: colors.unknownLink, dashSize: 0.3, gapSize: 0.25, transparent: true, opacity: 0.55,
  });
  const line = new THREE.Line(geo, mat);
  line.computeLineDistances();
  let active = true;
  let highlight = false;
  const apply = () => { mat.opacity = !active ? 0.15 : highlight ? 1 : 0.55; };
  return {
    object: line,
    update: () => {},
    setActive: (a) => { active = a; apply(); },
    setHighlight: (h) => { highlight = h; apply(); },
    dispose: () => { geo.dispose(); mat.dispose(); },
  };
}

/** An arcing beam from a gateway up to the internet globe. */
export function uplink(from: THREE.Vector3, to: THREE.Vector3, current: boolean, color: number = colors.local): Link {
  const mid = from.clone().lerp(to, 0.5);
  mid.y += from.distanceTo(to) * 0.25;
  const curve = new THREE.QuadraticBezierCurve3(from, mid, to);
  const geo = new THREE.TubeGeometry(curve, 80, current ? 0.07 : 0.045, 8, false);
  const mat = new THREE.MeshBasicMaterial({
    color, transparent: true, opacity: current ? 0.55 : 0.18,
    blending: THREE.AdditiveBlending, depthWrite: false, toneMapped: false,
  });
  const tube = new THREE.Mesh(geo, mat);
  const packets = new Packets(curve, color, current ? 6 : 2, 0.08, current ? 1.8 : 1.2);
  packets.group.visible = current;
  const group = new THREE.Group();
  group.add(tube, packets.group);
  return {
    object: group,
    update: (t) => current && packets.update(t),
    setActive: () => {},
    setHighlight: (h) => { mat.opacity = h ? 0.9 : current ? 0.55 : 0.18; },
    dispose: () => { geo.dispose(); mat.dispose(); packets.dispose(); },
  };
}
