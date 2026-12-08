// A network in the 3D world: its platform, devices and the links between them.
import * as THREE from "three";
import { CSS2DObject } from "three/examples/jsm/renderers/CSS2DRenderer.js";
import { displayName, isOnline, type Device, type Network } from "../api";
import { colors, typeColor } from "../theme";
import { layoutDevices } from "./layout";
import { cable, unknownLink, wifi, type Link } from "./links";
import { buildModel, type DeviceModel } from "./models";
import { broadcastRings, platform, type Platform } from "./scenery";

export interface DeviceNode {
  device: Device;
  model: DeviceModel;
  /** Positioned container (model + base) on the platform. */
  root: THREE.Group;
  hit: THREE.Mesh;
  label: CSS2DObject;
  labelEl: HTMLDivElement;
  statusMat: THREE.MeshBasicMaterial;
  haloMat: THREE.MeshBasicMaterial;
  link?: Link;
  online: boolean;
  spawnAt: number; // time the spawn animation started, or -1
}

const haloTexture = (() => {
  const c = document.createElement("canvas");
  c.width = c.height = 128;
  const g = c.getContext("2d")!;
  const grad = g.createRadialGradient(64, 64, 0, 64, 64, 64);
  grad.addColorStop(0, "rgba(255,255,255,0.9)");
  grad.addColorStop(0.5, "rgba(255,255,255,0.25)");
  grad.addColorStop(1, "rgba(255,255,255,0)");
  g.fillStyle = grad;
  g.fillRect(0, 0, 128, 128);
  return new THREE.CanvasTexture(c);
})();
const haloGeo = new THREE.CircleGeometry(1.5, 48);
const statusGeo = new THREE.RingGeometry(1.0, 1.08, 64);

function easeOutBack(x: number): number {
  const c1 = 1.70158;
  const c3 = c1 + 1;
  return 1 + c3 * Math.pow(x - 1, 3) + c1 * Math.pow(x - 1, 2);
}

export class Cluster {
  readonly group = new THREE.Group();
  readonly nodes = new Map<number, DeviceNode>();
  network!: Network;
  radius = 0;
  current = false;

  private platform?: Platform;
  private readonly linkGroup = new THREE.Group();
  private readonly broadcast = broadcastRings(colors.wifi);
  private readonly label: CSS2DObject;
  private readonly labelEl: HTMLDivElement;
  private linkSignature = "";

  constructor(readonly id: number) {
    this.group.add(this.linkGroup, this.broadcast.group);
    this.labelEl = document.createElement("div");
    this.labelEl.className = "net-label";
    this.label = new CSS2DObject(this.labelEl);
    this.group.add(this.label);
  }

  get topY(): number {
    return this.platform?.topY ?? 0.4;
  }

  /** Every object that can be clicked. */
  hitTargets(): THREE.Object3D[] {
    const targets: THREE.Object3D[] = [...this.nodes.values()].map((n) => n.hit);
    if (this.platform) targets.push(this.platform.top);
    return targets;
  }

  sync(network: Network, current: boolean, now: number, animateNew: boolean): void {
    this.network = network;
    this.current = current;
    const layout = layoutDevices(network.devices);

    if (!this.platform || Math.abs(layout.radius - this.radius) > 0.01) {
      if (this.platform) {
        this.group.remove(this.platform.group);
        this.platform.dispose();
      }
      this.radius = layout.radius;
      this.platform = platform(this.radius, network.remote ? colors.global : colors.local);
      this.platform.top.userData = { kind: "network", networkId: network.id };
      this.group.add(this.platform.group);
    }
    this.platform.setCurrent(current);

    // Create, update and remove device nodes.
    const seen = new Set<number>();
    for (const d of network.devices) {
      seen.add(d.id);
      let node = this.nodes.get(d.id);
      if (node && node.device.type !== d.type) {
        this.removeNode(node);
        node = undefined;
      }
      if (!node) {
        node = this.createNode(d, animateNew ? now : -1);
        this.nodes.set(d.id, node);
      }
      node.device = d;
      const p = layout.positions.get(d.id)!;
      node.root.position.set(p.x, this.topY, p.z);
      // Face outwards, towards where the camera usually is; the router
      // faces away from the globe.
      node.root.rotation.y = d.is_gateway ? this.outwardAngle() : Math.atan2(p.x, p.z);
      this.updateLabel(node);
    }
    for (const node of [...this.nodes.values()]) {
      if (!seen.has(node.device.id)) this.removeNode(node);
    }

    // Rebuild links when devices, types or connections change.
    const signature = network.devices
      .map((d) => `${d.id}:${d.type}:${d.connection}:${layout.positions.get(d.id)!.x.toFixed(2)}`)
      .join("|");
    if (signature !== this.linkSignature) {
      this.linkSignature = signature;
      this.rebuildLinks();
    }

    for (const node of this.nodes.values()) this.setOnline(node, isOnline(node.device, network));

    const gateway = network.devices.find((d) => d.is_gateway);
    const hasWifi = network.devices.some((d) => d.connection === "wifi" && isOnline(d, network));
    this.broadcast.group.visible = hasWifi && !!gateway;
    this.broadcast.group.position.set(0, this.topY + 0.03, 0);

    // Network name in front of the platform, on the side facing away from the globe.
    const out = this.outward();
    this.label.position.set(out.x * (this.radius + 1.2), this.topY, out.z * (this.radius + 1.2));
    const online = network.devices.filter((d) => isOnline(d, network)).length;
    this.labelEl.innerHTML = "";
    const name = document.createElement("div");
    name.className = "net-name";
    name.textContent = network.name;
    const meta = document.createElement("div");
    meta.className = "net-meta";
    meta.textContent = network.meta ? network.meta : network.mode === ""
      ? `${network.subnet} · waiting for your decision`
      : network.mode === "ignored"
        ? `${network.subnet} · not monitored`
        : `${network.subnet} · ${online}/${network.devices.length} online${network.mode === "passive" ? " · passive" : ""}`;
    this.labelEl.append(name, meta);
    this.labelEl.classList.toggle("current", current);
    this.labelEl.classList.toggle("global", !!network.remote);
  }

  /** Direction pointing away from the globe (world origin), in the XZ plane. */
  outward(): THREE.Vector3 {
    const v = new THREE.Vector3(this.group.position.x, 0, this.group.position.z);
    return v.lengthSq() < 1e-6 ? new THREE.Vector3(0, 0, 1) : v.normalize();
  }

  private outwardAngle(): number {
    const o = this.outward();
    return Math.atan2(o.x, o.z);
  }

  /** Call after the cluster moves so outward-facing parts follow. */
  reorient(): void {
    const gw = [...this.nodes.values()].find((n) => n.device.is_gateway);
    if (gw) gw.root.rotation.y = this.outwardAngle();
    const out = this.outward();
    this.label.position.set(out.x * (this.radius + 1.2), this.topY, out.z * (this.radius + 1.2));
    this.linkSignature = ""; // the router's antennas moved
    this.rebuildLinks();
  }

  private createNode(d: Device, spawnAt: number): DeviceNode {
    const model = buildModel(d.type);
    const root = new THREE.Group();
    root.add(model.root);

    const accent = typeColor[d.type];
    const haloMat = new THREE.MeshBasicMaterial({
      map: haloTexture, color: accent, transparent: true, opacity: 0.16, depthWrite: false,
      blending: THREE.AdditiveBlending, toneMapped: false,
    });
    const halo = new THREE.Mesh(haloGeo, haloMat);
    halo.rotation.x = -Math.PI / 2;
    halo.position.y = 0.01;
    root.add(halo);

    const statusMat = new THREE.MeshBasicMaterial({ color: colors.online, transparent: true, opacity: 0.7 });
    const status = new THREE.Mesh(statusGeo, statusMat);
    status.rotation.x = -Math.PI / 2;
    status.position.y = 0.015;
    root.add(status);

    const hitHeight = model.height + 0.6;
    const hit = new THREE.Mesh(
      new THREE.CylinderGeometry(1.1, 1.1, hitHeight, 12),
      new THREE.MeshBasicMaterial({ transparent: true, opacity: 0, depthWrite: false }),
    );
    hit.position.y = hitHeight / 2;
    hit.userData = { kind: "device", networkId: d.network_id, deviceId: d.id };
    root.add(hit);

    const labelEl = document.createElement("div");
    labelEl.className = "dev-label";
    const label = new CSS2DObject(labelEl);
    label.position.y = model.height + 0.3;
    root.add(label);

    model.glows.forEach((m) => (m.userData.base = m.emissiveIntensity));
    if (spawnAt >= 0) root.scale.setScalar(0.001);
    this.group.add(root);
    return { device: d, model, root, hit, label, labelEl, statusMat, haloMat, online: true, spawnAt };
  }

  private removeNode(node: DeviceNode): void {
    this.group.remove(node.root);
    node.label.element.remove();
    node.model.materials.forEach((m) => m.dispose());
    node.statusMat.dispose();
    node.haloMat.dispose();
    node.hit.geometry.dispose();
    (node.hit.material as THREE.Material).dispose();
    node.link?.dispose();
    this.nodes.delete(node.device.id);
  }

  private updateLabel(node: DeviceNode): void {
    const d = node.device;
    node.labelEl.innerHTML = "";
    const name = document.createElement("span");
    name.className = "name";
    name.textContent = displayName(d);
    const ip = document.createElement("span");
    ip.className = "ip";
    ip.textContent = d.ip;
    node.labelEl.append(name, ip);
    node.labelEl.classList.toggle("gateway", d.is_gateway);
    node.labelEl.classList.toggle("self", d.is_self);
  }

  private setOnline(node: DeviceNode, online: boolean): void {
    node.online = online;
    node.statusMat.color.set(online ? colors.online : colors.offline);
    node.haloMat.opacity = online ? 0.16 : 0.03;
    for (const m of node.model.materials) {
      const wantTransparent = !online || m.userData.transparent === true;
      if (m.userData.transparent === undefined) m.userData.transparent = m.transparent;
      if (m.transparent !== wantTransparent) {
        m.transparent = wantTransparent;
        m.needsUpdate = true;
      }
      if (m.userData.opacity === undefined) m.userData.opacity = m.opacity;
      m.opacity = online ? m.userData.opacity : Math.min(m.userData.opacity, 0.3);
    }
    for (const g of node.model.glows) g.emissiveIntensity = online ? g.userData.base : g.userData.base * 0.12;
    node.labelEl.classList.toggle("offline", !online);
    node.link?.setActive(online);
  }

  private rebuildLinks(): void {
    for (const node of this.nodes.values()) {
      if (node.link) {
        this.linkGroup.remove(node.link.object);
        node.link.dispose();
        node.link = undefined;
      }
    }
    const gw = [...this.nodes.values()].find((n) => n.device.is_gateway);
    if (!gw) return;
    const top = this.topY;
    const gwPort = new THREE.Vector3(0, top + 0.3, 0);

    for (const node of this.nodes.values()) {
      if (node === gw) continue;
      const pos = node.root.position;
      let link: Link;
      switch (node.device.connection) {
        case "wifi": {
          // Radio waves run along the floor and stop short of both ends,
          // so they never pass in front of a device.
          const floorY = top + 0.03;
          const dir = new THREE.Vector3(pos.x, 0, pos.z).normalize();
          const dist = Math.hypot(pos.x, pos.z);
          link = wifi(
            new THREE.Vector3(dir.x * 1.9, floorY, dir.z * 1.9),
            new THREE.Vector3(dir.x * (dist - 1.25), floorY, dir.z * (dist - 1.25)),
          );
          break;
        }
        case "wired":
          link = cable(gwPort, new THREE.Vector3(pos.x, top + 0.25, pos.z), top);
          break;
        default:
          link = unknownLink(new THREE.Vector3(0, top + 0.35, 0), new THREE.Vector3(pos.x, top + 0.35, pos.z));
      }
      link.setActive(node.online);
      node.link = link;
      this.linkGroup.add(link.object);
    }
  }

  update(t: number): void {
    this.platform?.update(t);
    this.broadcast.update(t);
    for (const node of this.nodes.values()) {
      node.model.animate?.(t);
      node.link?.update(t);
      if (node.spawnAt >= 0) {
        const p = Math.min(1, (t - node.spawnAt) / 1.1);
        node.root.scale.setScalar(Math.max(0.001, easeOutBack(p)));
        if (p >= 1) node.spawnAt = -1;
      }
    }
  }

  /** Hide the big network name, e.g. when it's the only network. */
  setLabelVisible(on: boolean): void {
    // The label renderer controls style.display itself, so use a class.
    this.labelEl.classList.toggle("hidden", !on);
  }

  setPlatformHighlight(on: boolean): void {
    this.platform?.setHighlight(on);
  }

  dispose(): void {
    for (const node of [...this.nodes.values()]) this.removeNode(node);
    this.platform?.dispose();
    this.label.element.remove();
  }
}
