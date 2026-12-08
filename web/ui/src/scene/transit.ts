// The transit layer: routers on learned routes that no organisation could be
// identified for. Instead of sharing one platform, each floats on its own
// level between the local networks and the organisations, at its place
// along the routes it's on, so the paths in between read clearly.
import * as THREE from "three";
import { CSS2DObject } from "three/examples/jsm/renderers/CSS2DRenderer.js";
import type { Device, Network } from "../api";
import { colors } from "../theme";
import { buildModel, type DeviceModel } from "./models";

export interface TransitNode {
  device: Device;
  root: THREE.Group;
  model: DeviceModel;
  hit: THREE.Mesh;
  labelEl: HTMLDivElement;
}

const hitGeo = new THREE.CylinderGeometry(0.9, 0.9, 1.4, 12);
const SCALE = 0.7;

export class TransitLayer {
  readonly group = new THREE.Group();
  readonly nodes = new Map<string, TransitNode>(); // by IP
  network: Network | null = null;
  private ring?: THREE.Mesh;

  /** Creates and removes router nodes to match the network's devices. */
  sync(network: Network | null): void {
    this.network = network;
    const want = new Map((network?.devices ?? []).filter((d) => !d.is_gateway).map((d) => [d.ip, d]));
    for (const [ip, node] of this.nodes) {
      if (!want.has(ip)) this.remove(node);
    }
    for (const [ip, d] of want) {
      const node = this.nodes.get(ip) ?? this.create(d);
      node.device = d;
      node.hit.userData = { kind: "device", networkId: d.network_id, deviceId: d.id };
      node.labelEl.replaceChildren();
      const name = document.createElement("span");
      name.className = "name";
      name.textContent = d.name;
      const addr = document.createElement("span");
      addr.className = "ip";
      addr.textContent = d.ip;
      node.labelEl.append(name, addr);
      node.labelEl.classList.toggle("offline", !d.online);
      this.nodes.set(ip, node);
    }
  }

  /** Places a router; y is the layer's height. */
  place(ip: string, pos: THREE.Vector3): void {
    this.nodes.get(ip)?.root.position.copy(pos);
  }

  /** A faint ring marking the layer, at its height and radius. */
  setRing(height: number, radius: number): void {
    if (this.ring) {
      this.group.remove(this.ring);
      this.ring.geometry.dispose();
      (this.ring.material as THREE.Material).dispose();
      this.ring = undefined;
    }
    if (!this.nodes.size || radius <= 0) return;
    const ring = new THREE.Mesh(
      new THREE.TorusGeometry(radius, 0.05, 6, 200),
      new THREE.MeshBasicMaterial({ color: colors.hop, transparent: true, opacity: 0.18, toneMapped: false, depthWrite: false }),
    );
    ring.rotation.x = Math.PI / 2;
    ring.position.y = height;
    this.ring = ring;
    this.group.add(ring);
  }

  /** Top of a router, where links attach. */
  top(ip: string): THREE.Vector3 | null {
    const n = this.nodes.get(ip);
    if (!n) return null;
    return n.root.position.clone().add(new THREE.Vector3(0, n.model.height * SCALE + 0.15, 0));
  }

  hitTargets(): THREE.Object3D[] {
    return [...this.nodes.values()].map((n) => n.hit);
  }

  setHighlight(selected: number | null, hovered: number | null): void {
    for (const n of this.nodes.values()) {
      const sel = n.device.id === selected;
      const hov = n.device.id === hovered;
      n.labelEl.classList.toggle("selected", sel);
      n.labelEl.classList.toggle("hovered", hov);
      n.root.scale.setScalar(SCALE * (sel || hov ? 1.15 : 1));
    }
  }

  update(t: number): void {
    for (const n of this.nodes.values()) n.model.animate?.(t);
  }

  fadeLabels(camera: THREE.Camera): void {
    for (const n of this.nodes.values()) {
      const d = camera.position.distanceTo(n.root.position);
      const pinned = n.labelEl.classList.contains("selected") || n.labelEl.classList.contains("hovered");
      const opacity = pinned ? 1 : Math.max(0, Math.min(1, (40 - d) / 10));
      n.labelEl.style.opacity = String(opacity);
      n.labelEl.style.visibility = opacity > 0.01 ? "visible" : "hidden";
    }
  }

  private create(d: Device): TransitNode {
    const model = buildModel("router");
    const root = new THREE.Group();
    root.scale.setScalar(SCALE);
    root.add(model.root);
    const hit = new THREE.Mesh(hitGeo, new THREE.MeshBasicMaterial({ transparent: true, opacity: 0, depthWrite: false }));
    hit.position.y = 0.6;
    root.add(hit);
    const labelEl = document.createElement("div");
    labelEl.className = "dev-label transit";
    const label = new CSS2DObject(labelEl);
    label.position.y = model.height + 0.5;
    root.add(label);
    this.group.add(root);
    return { device: d, root, model, hit, labelEl };
  }

  private remove(node: TransitNode): void {
    this.group.remove(node.root);
    node.labelEl.remove();
    node.model.materials.forEach((m) => m.dispose());
    (node.hit.material as THREE.Material).dispose();
    this.nodes.delete(node.device.ip);
  }
}
