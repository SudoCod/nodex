// The upstream map: what lies beyond the current network's gateway. The
// route's routers sit along the gateway's uplink; around the globe float the
// networks this computer talks to (grouped by owner) and its public DNS
// servers. Labels use textContent only: everything here comes from the network.
import * as THREE from "three";
import { CSS2DObject } from "three/examples/jsm/renderers/CSS2DRenderer.js";
import type { Owner, PathHop, Resolver } from "../api";
import { ownerName } from "../api";
import { colors } from "../theme";

export interface OwnerGroup {
  key: string; // "as:13335" or "ip:198.51.100.7"
  owner?: Owner;
  label: string;
  hosts: number;
}

export interface UpstreamData {
  networkId: number;
  gatewayIP: string;
  publicIP?: string;
  provider?: Owner;
  hops: PathHop[];
  target: string;
  reached: boolean;
  resolvers: Resolver[];
  groups: OwnerGroup[];
}

interface Item {
  key: string;
  root: THREE.Object3D;
  hit: THREE.Mesh;
  labelEl: HTMLDivElement;
  mats: THREE.Material[];
  geos: THREE.BufferGeometry[];
  base: number;
}

const geoCache = {
  hop: new THREE.OctahedronGeometry(0.42, 0),
  silent: new THREE.TorusGeometry(0.28, 0.04, 6, 24),
  sat: new THREE.IcosahedronGeometry(1, 1),
  hit: new THREE.SphereGeometry(1, 10, 8),
};

/** Upstream items are selected by key: "public", "hop:3", "dns:<ip>", "group:<key>". */
export class UpstreamMap {
  readonly group = new THREE.Group();
  private items: Item[] = [];
  private lines: { obj: THREE.Line; geo: THREE.BufferGeometry; mat: THREE.Material }[] = [];
  private signature = "";
  private highlighted = "";

  hitTargets(): THREE.Object3D[] {
    return this.items.map((i) => i.hit);
  }

  /** Rebuild when the data or positions change. */
  sync(data: UpstreamData | null, gateway: THREE.Vector3 | null, globeCentre: THREE.Vector3, globeRadius: number): void {
    const sig = JSON.stringify([data, gateway?.toArray()]);
    if (sig === this.signature) return;
    this.signature = sig;
    this.clear();
    if (!data) return;

    // Route: along the same arc as the gateway's uplink.
    if (gateway) {
      const to = globeCentre.clone().add(gateway.clone().sub(globeCentre).normalize().multiplyScalar(globeRadius));
      const mid = gateway.clone().lerp(to, 0.5);
      mid.y += gateway.distanceTo(to) * 0.25;
      const curve = new THREE.QuadraticBezierCurve3(gateway, mid, to);

      // The first hop is normally the router itself, and the last the
      // trace target: both are already drawn (router, globe).
      const hops = data.hops.filter((h) => h.ip !== data.gatewayIP && !(data.reached && h.ip === data.target));
      const stops: { key: string; kind: "public" | "hop" | "silent"; title: string; sub: string }[] = [];
      if (data.publicIP) {
        stops.push({ key: "public", kind: "public", title: data.provider ? ownerName(data.provider) : "Public address", sub: data.publicIP });
      }
      for (const h of hops) {
        stops.push(h.ip
          ? { key: `hop:${h.hop}`, kind: "hop", title: h.owner ? ownerName(h.owner) : `Hop ${h.hop}`, sub: h.ip }
          : { key: `hop:${h.hop}`, kind: "silent", title: "", sub: "" });
      }
      stops.forEach((s, i) => {
        const p = curve.getPoint((i + 1) / (stops.length + 1));
        this.addItem(s.key, p, s.kind === "silent" ? "silent" : "hop", s.kind === "public" ? colors.uplink : colors.hop, 1, s.title, s.sub);
      });
    }

    // Satellites around the globe: public DNS servers, then the networks
    // this computer talks to, largest first.
    const sats: { key: string; color: number; size: number; title: string; sub: string }[] = [];
    for (const r of data.resolvers) {
      if (r.kind !== "public" && r.kind !== "carrier_nat") continue;
      sats.push({ key: `dns:${r.ip}`, color: colors.dns, size: 0.55, title: r.owner ? ownerName(r.owner) : "DNS server", sub: `DNS ${r.ip}` });
    }
    for (const g of data.groups.slice(0, 14)) {
      sats.push({
        key: `group:${g.key}`, color: colors.remote, size: 0.45 + Math.min(1.1, Math.log2(1 + g.hosts) * 0.28),
        title: g.label, sub: `${g.hosts} host${g.hosts === 1 ? "" : "s"}`,
      });
    }
    const ring = globeRadius + 6.5;
    sats.forEach((s, i) => {
      const a = (i / Math.max(1, sats.length)) * Math.PI * 2 + 0.4;
      const y = globeCentre.y + 2.2 * Math.sin(i * 1.7) + (i % 2 ? 1.2 : -0.6);
      const p = new THREE.Vector3(globeCentre.x + Math.cos(a) * ring, y, globeCentre.z + Math.sin(a) * ring);
      this.addItem(s.key, p, "sat", s.color, s.size, s.title, s.sub);
      const surface = globeCentre.clone().add(p.clone().sub(globeCentre).normalize().multiplyScalar(globeRadius * 1.05));
      this.addLine(surface, p, s.color);
    });
    this.setHighlight(this.highlighted);
  }

  private addItem(key: string, pos: THREE.Vector3, kind: "hop" | "silent" | "sat", color: number, size: number, title: string, sub: string): void {
    const root = new THREE.Group();
    root.position.copy(pos);
    const mat = new THREE.MeshStandardMaterial({
      color, emissive: color, emissiveIntensity: kind === "silent" ? 0.25 : 0.9,
      roughness: 0.35, metalness: 0.2, transparent: kind === "silent", opacity: kind === "silent" ? 0.5 : 1,
    });
    const geo = kind === "hop" ? geoCache.hop : kind === "silent" ? geoCache.silent : geoCache.sat;
    const mesh = new THREE.Mesh(geo, mat);
    mesh.scale.setScalar(size);
    root.add(mesh);

    const hitMat = new THREE.MeshBasicMaterial({ transparent: true, opacity: 0, depthWrite: false });
    const hit = new THREE.Mesh(geoCache.hit, hitMat);
    hit.scale.setScalar(Math.max(0.7, size * 1.3));
    hit.userData = { kind: "upstream", key };
    root.add(hit);

    const labelEl = document.createElement("div");
    labelEl.className = `dev-label up-label ${kind}`;
    if (title) {
      const n = document.createElement("span");
      n.className = "name";
      n.textContent = title;
      labelEl.append(n);
    }
    if (sub) {
      const s = document.createElement("span");
      s.className = "ip";
      s.textContent = sub;
      labelEl.append(s);
    }
    if (!title && !sub) labelEl.hidden = true;
    const label = new CSS2DObject(labelEl);
    label.position.y = size + 0.5;
    root.add(label);

    this.group.add(root);
    this.items.push({ key, root, hit, labelEl, mats: [mat, hitMat], geos: [], base: mat.emissiveIntensity });
  }

  private addLine(from: THREE.Vector3, to: THREE.Vector3, color: number): void {
    const geo = new THREE.BufferGeometry().setFromPoints([from, to]);
    const mat = new THREE.LineBasicMaterial({ color, transparent: true, opacity: 0.25 });
    const obj = new THREE.Line(geo, mat);
    this.group.add(obj);
    this.lines.push({ obj, geo, mat });
  }

  setHighlight(key: string): void {
    this.highlighted = key;
    for (const i of this.items) {
      const on = i.key === key;
      i.root.scale.setScalar(on ? 1.25 : 1);
      i.labelEl.classList.toggle("selected", on);
    }
  }

  update(t: number): void {
    for (const [n, i] of this.items.entries()) {
      i.root.children[0].rotation.y = t * 0.4 + n;
      const m = i.mats[0] as THREE.MeshStandardMaterial;
      m.emissiveIntensity = i.base * (0.85 + 0.15 * Math.sin(t * 2 + n));
    }
  }

  /** Labels are shown when the camera is near enough to read them. */
  fadeLabels(camera: THREE.Camera): void {
    const tmp = new THREE.Vector3();
    for (const i of this.items) {
      const d = camera.position.distanceTo(i.root.getWorldPosition(tmp));
      const on = i.labelEl.classList.contains("selected") || d < 70;
      i.labelEl.style.opacity = on ? "1" : "0";
      i.labelEl.style.visibility = on ? "visible" : "hidden";
    }
  }

  /** World position of an item, for flying the camera to it. */
  position(key: string): THREE.Vector3 | null {
    const i = this.items.find((x) => x.key === key);
    return i ? i.root.getWorldPosition(new THREE.Vector3()) : null;
  }

  private clear(): void {
    for (const i of this.items) {
      this.group.remove(i.root);
      i.labelEl.remove();
      i.mats.forEach((m) => m.dispose());
    }
    for (const l of this.lines) {
      this.group.remove(l.obj);
      l.geo.dispose();
      l.mat.dispose();
    }
    this.items = [];
    this.lines = [];
  }

  dispose(): void {
    this.clear();
  }
}
