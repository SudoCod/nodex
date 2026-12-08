// Procedural 3D models for each device type. Everything is built from
// primitives so the dashboard needs no asset files.
import * as THREE from "three";
import { RoundedBoxGeometry } from "three/examples/jsm/geometries/RoundedBoxGeometry.js";
import type { DeviceType } from "../api";
import { typeColor } from "../theme";

export interface DeviceModel {
  root: THREE.Group;
  /** Height of the model's top, used to place labels and links. */
  height: number;
  /** Where wireless links attach (antenna tip, top of the device). */
  radioPoint: THREE.Vector3;
  /** Materials that glow; dimmed when the device is offline. */
  glows: THREE.MeshStandardMaterial[];
  /** All materials, so the whole model can fade when offline. */
  materials: THREE.Material[];
  /** Optional per-frame animation. */
  animate?: (t: number) => void;
}

const geometryCache = new Map<string, THREE.BufferGeometry>();
function cached<T extends THREE.BufferGeometry>(key: string, make: () => T): T {
  let g = geometryCache.get(key);
  if (!g) {
    g = make();
    geometryCache.set(key, g);
  }
  return g as T;
}

const rbox = (w: number, h: number, d: number, r = 0.06) =>
  cached(`rb:${w}:${h}:${d}:${r}`, () => new RoundedBoxGeometry(w, h, d, 4, r));
const box = (w: number, h: number, d: number) =>
  cached(`b:${w}:${h}:${d}`, () => new THREE.BoxGeometry(w, h, d));
const cyl = (rt: number, rb: number, h: number, seg = 32) =>
  cached(`c:${rt}:${rb}:${h}:${seg}`, () => new THREE.CylinderGeometry(rt, rb, h, seg));
const plane = (w: number, h: number) =>
  cached(`p:${w}:${h}`, () => new THREE.PlaneGeometry(w, h));
const torus = (r: number, t: number) =>
  cached(`t:${r}:${t}`, () => new THREE.TorusGeometry(r, t, 12, 64));
const sphere = (r: number) => cached(`s:${r}`, () => new THREE.SphereGeometry(r, 24, 16));

class Kit {
  readonly glows: THREE.MeshStandardMaterial[] = [];
  readonly materials: THREE.Material[] = [];
  readonly root = new THREE.Group();
  constructor(readonly accent: number) {}

  private track<M extends THREE.Material>(m: M): M {
    this.materials.push(m);
    return m;
  }
  /** Light satin shell (laptops, phones, printers). */
  shell(color = 0xdfe4ee) {
    return this.track(new THREE.MeshPhysicalMaterial({
      color, roughness: 0.32, metalness: 0.25, clearcoat: 0.6, clearcoatRoughness: 0.25,
    }));
  }
  /** Dark anodised body (routers, TVs, consoles). */
  dark(color = 0x1a2030) {
    return this.track(new THREE.MeshPhysicalMaterial({
      color, roughness: 0.38, metalness: 0.55, clearcoat: 0.4,
    }));
  }
  /** Display panel: dark glass lit with the accent colour. */
  screen(intensity = 0.4) {
    const m = this.track(new THREE.MeshStandardMaterial({
      color: 0x060a14, emissive: this.accent, emissiveIntensity: intensity, roughness: 0.15, metalness: 0.1,
    }));
    this.glows.push(m);
    return m;
  }
  /** Matte white (paper). */
  paper() {
    return this.track(new THREE.MeshStandardMaterial({ color: 0xffffff, roughness: 0.9 }));
  }
  /** Bright LEDs and light strips; these bloom. */
  glow(intensity = 1.8, color = this.accent) {
    const m = this.track(new THREE.MeshStandardMaterial({
      color, emissive: color, emissiveIntensity: intensity, toneMapped: false,
    }));
    this.glows.push(m);
    return m;
  }
  add(geo: THREE.BufferGeometry, mat: THREE.Material, x = 0, y = 0, z = 0, parent: THREE.Object3D = this.root) {
    const mesh = new THREE.Mesh(geo, mat);
    mesh.position.set(x, y, z);
    mesh.castShadow = true;
    mesh.receiveShadow = true;
    parent.add(mesh);
    return mesh;
  }
  done(height: number, radioPoint: THREE.Vector3, animate?: (t: number) => void): DeviceModel {
    return { root: this.root, height, radioPoint, glows: this.glows, materials: this.materials, animate };
  }
}

function router(k: Kit, scale = 1.25): DeviceModel {
  const g = new THREE.Group();
  g.scale.setScalar(scale);
  k.root.add(g);
  const body = k.dark();
  k.add(rbox(1.8, 0.34, 1.1, 0.1), body, 0, 0.17, 0, g);
  k.add(box(1.3, 0.035, 0.02), k.glow(3), 0, 0.2, 0.56, g); // front light bar
  for (let i = 0; i < 5; i++) k.add(sphere(0.025), k.glow(3, i % 2 ? 0x3ddc84 : k.accent), -0.6 + i * 0.12, 0.2, 0.56, g);
  [-0.65, 0, 0.65].forEach((x, i) => {
    const a = new THREE.Group();
    a.position.set(x, 0.3, -0.45);
    a.rotation.z = (i - 1) * -0.28;
    a.rotation.x = -0.12;
    k.add(cyl(0.045, 0.055, 1.15), body, 0, 0.58, 0, a);
    k.add(sphere(0.06), k.glow(3.5), 0, 1.18, 0, a);
    g.add(a);
  });
  return k.done(1.7 * scale, new THREE.Vector3(0, 1.45 * scale, -0.45 * scale));
}

function accessPoint(k: Kit): DeviceModel {
  k.add(cyl(0.07, 0.09, 0.8), k.dark(), 0, 0.4, 0);
  k.add(cyl(0.62, 0.66, 0.18, 48), k.shell(0xaeb8c8), 0, 0.88, 0);
  const ring = k.add(torus(0.46, 0.025), k.glow(1.4), 0, 0.98, 0);
  ring.rotation.x = Math.PI / 2;
  return k.done(1.0, new THREE.Vector3(0, 1.0, 0));
}

function laptop(k: Kit): DeviceModel {
  const shell = k.shell(0xa9b3c4);
  k.add(rbox(1.45, 0.07, 0.98, 0.03), shell, 0, 0.035, 0);
  k.add(box(1.22, 0.006, 0.42), k.dark(0x10141d), 0, 0.072, -0.12); // keyboard
  k.add(box(0.5, 0.004, 0.28), k.dark(0x2a3140), 0, 0.072, 0.28); // trackpad
  const hinge = new THREE.Group();
  hinge.position.set(0, 0.07, -0.48);
  hinge.rotation.x = -0.32;
  k.root.add(hinge);
  k.add(rbox(1.45, 0.95, 0.045, 0.03), shell, 0, 0.475, 0, hinge);
  k.add(plane(1.32, 0.82), k.screen(), 0, 0.49, 0.025, hinge);
  return k.done(1.0, new THREE.Vector3(0, 1.0, -0.6));
}

function desktop(k: Kit): DeviceModel {
  const frame = k.dark(0x151a26);
  k.add(rbox(0.7, 0.04, 0.45, 0.02), k.shell(), 0, 0.02, 0.05);
  k.add(box(0.12, 0.55, 0.08), k.shell(), 0, 0.3, -0.05);
  k.add(rbox(1.8, 1.05, 0.07, 0.03), frame, 0, 1.05, 0);
  k.add(plane(1.7, 0.95), k.screen(), 0, 1.05, 0.036);
  // tower
  k.add(rbox(0.42, 0.95, 0.9, 0.04), frame, 1.3, 0.475, -0.1);
  k.add(box(0.02, 0.8, 0.02), k.glow(3), 1.3, 0.5, 0.36);
  return k.done(1.6, new THREE.Vector3(0, 1.6, 0));
}

function phone(k: Kit, w = 0.52, h = 1.02): DeviceModel {
  k.add(rbox(0.5, 0.12, 0.32, 0.05), k.shell(0xe9edf3), 0, 0.06, 0); // dock
  const tilt = new THREE.Group();
  tilt.position.set(0, 0.1, 0);
  tilt.rotation.x = -0.22;
  k.root.add(tilt);
  k.add(rbox(w, h, 0.07, 0.07), k.dark(0x10131b), 0, h / 2, 0, tilt);
  k.add(plane(w - 0.06, h - 0.08), k.screen(0.5), 0, h / 2, 0.036, tilt);
  k.add(cyl(0.025, 0.025, 0.01, 16), k.dark(0x000000), 0, h - 0.08, 0.04, tilt).rotation.x = Math.PI / 2;
  return k.done(h + 0.15, new THREE.Vector3(0, h + 0.1, -0.15));
}

function tv(k: Kit): DeviceModel {
  const frame = k.dark(0x0f131c);
  [-0.85, 0.85].forEach((x) => {
    const leg = k.add(box(0.06, 0.32, 0.35), frame, x, 0.16, 0);
    leg.rotation.z = x > 0 ? 0.2 : -0.2;
  });
  k.add(rbox(2.5, 1.45, 0.08, 0.03), frame, 0, 1.02, 0);
  k.add(plane(2.4, 1.35), k.screen(0.5), 0, 1.02, 0.041);
  k.add(rbox(1.4, 0.1, 0.16, 0.04), frame, 0, 0.05, 0.35); // soundbar
  k.add(box(1.0, 0.012, 0.01), k.glow(2), 0, 0.06, 0.44);
  return k.done(1.8, new THREE.Vector3(0, 1.75, 0));
}

function printer(k: Kit): DeviceModel {
  const shell = k.shell(0xe6e9ef);
  k.add(rbox(1.25, 0.6, 0.95, 0.08), shell, 0, 0.3, 0);
  k.add(box(1.0, 0.02, 0.32), k.dark(0x1a1f2b), 0, 0.605, -0.12); // input slot
  k.add(box(0.85, 0.03, 0.5), k.dark(0x2a3040), 0, 0.2, 0.62); // output tray
  k.add(box(0.7, 0.01, 0.4), k.paper(), 0, 0.225, 0.6);
  k.add(box(0.3, 0.012, 0.12), k.screen(0.8), 0.38, 0.605, 0.32);
  return k.done(0.75, new THREE.Vector3(0, 0.7, 0));
}

function speaker(k: Kit): DeviceModel {
  const fabric = new THREE.MeshStandardMaterial({ color: 0x2b3140, roughness: 0.95, metalness: 0 });
  k.materials.push(fabric);
  k.add(cyl(0.34, 0.36, 0.95, 48), fabric, 0, 0.475, 0);
  k.add(cyl(0.34, 0.34, 0.04, 48), k.dark(0x151924), 0, 0.97, 0);
  const ring = k.add(torus(0.22, 0.02), k.glow(3), 0, 0.995, 0);
  ring.rotation.x = Math.PI / 2;
  return k.done(1.05, new THREE.Vector3(0, 1.0, 0), (t) => {
    ring.scale.setScalar(1 + Math.sin(t * 3) * 0.05);
  });
}

function camera(k: Kit): DeviceModel {
  const shell = k.shell(0xf2f4f7);
  k.add(cyl(0.3, 0.34, 0.08, 32), shell, 0, 0.04, 0);
  k.add(cyl(0.05, 0.05, 0.7, 16), shell, 0, 0.42, 0);
  const head = new THREE.Group();
  head.position.set(0, 0.85, 0);
  k.root.add(head);
  const body = k.add(cached("cap", () => new THREE.CapsuleGeometry(0.2, 0.5, 8, 24)), shell, 0, 0, 0, head);
  body.rotation.x = Math.PI / 2;
  const lens = k.add(cyl(0.13, 0.15, 0.08, 32), k.dark(0x07090f), 0, 0, 0.47, head);
  lens.rotation.x = Math.PI / 2;
  k.add(sphere(0.06), k.glow(2.5, 0x5ab0ff), 0, 0, 0.51, head);
  k.add(sphere(0.022), k.glow(4, 0xff3b3b), 0.12, 0.1, 0.48, head);
  return k.done(1.1, new THREE.Vector3(0, 1.1, 0), (t) => {
    head.rotation.y = Math.sin(t * 0.4) * 0.6;
  });
}

function consoleBox(k: Kit): DeviceModel {
  k.add(rbox(1.35, 0.3, 1.0, 0.08), k.dark(0x0f121a), 0, 0.15, 0);
  k.add(box(1.2, 0.02, 0.04), k.glow(3), 0, 0.31, 0.2);
  k.add(rbox(0.5, 0.12, 0.3, 0.06), k.shell(0xdde2ea), 0.95, 0.06, 0.55).rotation.y = -0.4; // controller
  return k.done(0.5, new THREE.Vector3(0, 0.45, 0));
}

function nas(k: Kit): DeviceModel {
  k.add(rbox(0.95, 1.05, 1.0, 0.06), k.dark(0x141925), 0, 0.525, 0);
  for (let i = 0; i < 4; i++) {
    k.add(box(0.18, 0.85, 0.02), k.shell(0xb7bfcc), -0.3 + i * 0.2, 0.52, 0.505);
    k.add(sphere(0.022), k.glow(3.5, i === 3 ? 0x3ddc84 : k.accent), -0.3 + i * 0.2, 0.9, 0.52);
  }
  return k.done(1.1, new THREE.Vector3(0, 1.1, 0));
}

/** A rack server: a short stack of 1U units with status lights. */
function server(k: Kit): DeviceModel {
  for (let u = 0; u < 3; u++) {
    const y = 0.2 + u * 0.34;
    k.add(rbox(1.15, 0.3, 0.95, 0.04), k.dark(0x121722), 0, y, 0);
    k.add(box(0.85, 0.05, 0.02), k.shell(0x8b94a6), -0.08, y, 0.48);
    k.add(sphere(0.024), k.glow(3.5, u === 0 ? 0x3ddc84 : k.accent), 0.45, y, 0.485);
  }
  // A thin activity light along the front edge of the top unit.
  const led = k.add(box(0.6, 0.025, 0.02), k.glow(2.5), -0.1, 0.92, 0.485);
  return k.done(1.05, new THREE.Vector3(0, 1.05, 0), (t) => {
    (led.material as THREE.MeshStandardMaterial).emissiveIntensity = 1.8 + Math.sin(t * 5) * 0.9;
  });
}

function iot(k: Kit): DeviceModel {
  k.add(cyl(0.38, 0.42, 0.2, 6), k.shell(0xeef1f5), 0, 0.1, 0);
  const ring = k.add(torus(0.3, 0.02), k.glow(3), 0, 0.205, 0);
  ring.rotation.x = Math.PI / 2;
  const orb = k.add(sphere(0.12), k.glow(2.2), 0, 0.33, 0);
  return k.done(0.5, new THREE.Vector3(0, 0.45, 0), (t) => {
    orb.position.y = 0.33 + Math.sin(t * 2) * 0.04;
  });
}

function unknown(k: Kit): DeviceModel {
  const g = new THREE.Group();
  g.position.y = 0.75;
  k.root.add(g);
  const solid = new THREE.MeshPhysicalMaterial({
    color: 0x9aa4b8, roughness: 0.2, metalness: 0.1, transmission: 0.6, thickness: 0.5, transparent: true, opacity: 0.85,
  });
  k.materials.push(solid);
  const ico = cached("ico", () => new THREE.IcosahedronGeometry(0.42, 0));
  k.add(ico, solid, 0, 0, 0, g);
  const edgesMat = new THREE.LineBasicMaterial({ color: k.accent, transparent: true, opacity: 0.9 });
  k.materials.push(edgesMat);
  g.add(new THREE.LineSegments(cached("icoEdges", () => new THREE.EdgesGeometry(ico)), edgesMat));
  k.add(cyl(0.25, 0.3, 0.06, 32), k.dark(), 0, 0.03, 0);
  return k.done(1.25, new THREE.Vector3(0, 1.2, 0), (t) => {
    g.rotation.y = t * 0.6;
    g.rotation.x = Math.sin(t * 0.5) * 0.3;
    g.position.y = 0.75 + Math.sin(t * 1.3) * 0.06;
  });
}

export function buildModel(type: DeviceType): DeviceModel {
  const k = new Kit(typeColor[type]);
  switch (type) {
    case "router": return router(k);
    case "access_point": return accessPoint(k);
    case "laptop": return laptop(k);
    case "desktop": return desktop(k);
    case "phone": return phone(k);
    case "tablet": return phone(k, 0.86, 1.15);
    case "tv": return tv(k);
    case "printer": return printer(k);
    case "speaker": return speaker(k);
    case "camera": return camera(k);
    case "console": return consoleBox(k);
    case "nas": return nas(k);
    case "iot": return iot(k);
    case "server": return server(k);
    default: return unknown(k);
  }
}
