// The 3D world: renderer, camera, post-processing, picking and camera moves.
import * as THREE from "three";
import { OrbitControls } from "three/examples/jsm/controls/OrbitControls.js";
import { RoomEnvironment } from "three/examples/jsm/environments/RoomEnvironment.js";
import { EffectComposer } from "three/examples/jsm/postprocessing/EffectComposer.js";
import { OutputPass } from "three/examples/jsm/postprocessing/OutputPass.js";
import { RenderPass } from "three/examples/jsm/postprocessing/RenderPass.js";
import { UnrealBloomPass } from "three/examples/jsm/postprocessing/UnrealBloomPass.js";
import { CSS2DRenderer } from "three/examples/jsm/renderers/CSS2DRenderer.js";
import type { Graph } from "../api";
import { colors } from "../theme";
import { Cluster } from "./cluster";
import { layoutNetworks } from "./layout";
import { uplink, type Link } from "./links";
import { floor, globe, starfield } from "./scenery";
import { UpstreamMap, type UpstreamData } from "./upstream";

export type Selection =
  | { kind: "device"; networkId: number; deviceId: number }
  | { kind: "network"; networkId: number }
  | { kind: "internet" }
  | { kind: "upstream"; key: string };

export interface WorldEvents {
  onSelect(selection: Selection | null): void;
}

interface Tween {
  fromPos: THREE.Vector3;
  toPos: THREE.Vector3;
  fromTarget: THREE.Vector3;
  toTarget: THREE.Vector3;
  start: number;
  duration: number;
}

const ease = (x: number) => (x < 0.5 ? 4 * x * x * x : 1 - Math.pow(-2 * x + 2, 3) / 2);

export class World {
  private readonly renderer: THREE.WebGLRenderer;
  private readonly labels: CSS2DRenderer;
  private readonly scene = new THREE.Scene();
  private readonly camera: THREE.PerspectiveCamera;
  private readonly controls: OrbitControls;
  private readonly composer: EffectComposer;
  private readonly bloom: UnrealBloomPass;
  private readonly sun: THREE.DirectionalLight;
  private readonly startedAt = performance.now();
  private readonly raycaster = new THREE.Raycaster();
  private readonly pointer = new THREE.Vector2(9, 9);
  private readonly globe = globe();
  private readonly clusters = new Map<number, Cluster>();
  private readonly uplinks: Link[] = [];
  private readonly upstream = new UpstreamMap();
  private upstreamData: UpstreamData | null = null;
  private currentId = 0;
  private readonly selectionRing: THREE.Mesh;
  private ringRadius = 30;
  private uplinkSignature = "";
  private hitTargets: THREE.Object3D[] = [];
  private hovered: Selection | null = null;
  private selected: Selection | null = null;
  private tween: Tween | null = null;
  private loaded = false;
  private pointerDown: { x: number; y: number } | null = null;

  constructor(private readonly container: HTMLElement, private readonly events: WorldEvents) {
    const w = container.clientWidth;
    const h = container.clientHeight;

    this.renderer = new THREE.WebGLRenderer({ antialias: true, powerPreference: "high-performance" });
    this.renderer.setPixelRatio(Math.min(window.devicePixelRatio, 1.75));
    this.renderer.setSize(w, h);
    this.renderer.toneMapping = THREE.ACESFilmicToneMapping;
    this.renderer.shadowMap.enabled = true;
    this.renderer.shadowMap.type = THREE.PCFShadowMap;
    this.renderer.toneMappingExposure = 0.95;
    container.appendChild(this.renderer.domElement);

    this.labels = new CSS2DRenderer();
    this.labels.setSize(w, h);
    this.labels.domElement.className = "labels";
    container.appendChild(this.labels.domElement);

    this.scene.background = new THREE.Color(colors.background);
    this.scene.fog = new THREE.FogExp2(colors.fog, 0.0065);
    const pmrem = new THREE.PMREMGenerator(this.renderer);
    this.scene.environment = pmrem.fromScene(new RoomEnvironment(), 0.04).texture;
    this.scene.environmentIntensity = 0.4;

    this.camera = new THREE.PerspectiveCamera(48, w / h, 0.1, 2500);
    this.camera.position.set(0, 90, 140);

    this.controls = new OrbitControls(this.camera, this.renderer.domElement);
    this.controls.enableDamping = true;
    this.controls.dampingFactor = 0.07;
    this.controls.maxPolarAngle = Math.PI * 0.47;
    this.controls.minDistance = 3;
    this.controls.maxDistance = 420;
    this.controls.target.set(0, 4, 0);
    this.controls.addEventListener("start", () => (this.tween = null));

    this.scene.add(new THREE.HemisphereLight(0x9cc0ff, 0x0a0e18, 0.7));
    this.sun = new THREE.DirectionalLight(0xffffff, 2.2);
    this.sun.position.set(18, 36, 22);
    this.sun.castShadow = true;
    this.sun.shadow.mapSize.set(2048, 2048);
    this.sun.shadow.bias = -0.0004;
    this.sun.shadow.normalBias = 0.02;
    this.sun.shadow.radius = 4;
    this.setShadowArea(new THREE.Vector3(), 20);
    this.scene.add(this.sun, this.sun.target);
    const rim = new THREE.DirectionalLight(0x5b8cff, 0.8);
    rim.position.set(-30, 12, -25);
    this.scene.add(rim);

    this.scene.add(starfield(), floor(), this.globe.group, this.upstream.group);

    this.selectionRing = new THREE.Mesh(
      new THREE.TorusGeometry(1.35, 0.04, 8, 96),
      new THREE.MeshBasicMaterial({ color: colors.selection, toneMapped: false }),
    );
    (this.selectionRing.material as THREE.MeshBasicMaterial).color.multiplyScalar(2);
    this.selectionRing.rotation.x = Math.PI / 2;
    this.selectionRing.visible = false;
    this.scene.add(this.selectionRing);

    this.composer = new EffectComposer(this.renderer);
    this.composer.addPass(new RenderPass(this.scene, this.camera));
    this.bloom = new UnrealBloomPass(new THREE.Vector2(w, h), 0.55, 0.45, 0.92);
    this.composer.addPass(this.bloom);
    this.composer.addPass(new OutputPass());

    window.addEventListener("resize", () => this.resize());
    const el = this.renderer.domElement;
    el.addEventListener("pointermove", (e) => this.setPointer(e));
    el.addEventListener("pointerleave", () => this.pointer.set(9, 9));
    el.addEventListener("pointerdown", (e) => (this.pointerDown = { x: e.clientX, y: e.clientY }));
    el.addEventListener("pointerup", (e) => this.click(e));

    this.renderer.setAnimationLoop(() => this.frame());
  }

  private now(): number {
    return (performance.now() - this.startedAt) / 1000;
  }

  // ---------------------------------------------------------------- data

  update(graph: Graph): void {
    const now = this.now();
    const currentId = graph.status.current_network_id;
    this.currentId = currentId;
    const ids = new Set(graph.networks.map((n) => n.id));

    for (const network of graph.networks) {
      let cluster = this.clusters.get(network.id);
      if (!cluster) {
        cluster = new Cluster(network.id);
        this.clusters.set(network.id, cluster);
        this.scene.add(cluster.group);
      }
      cluster.sync(network, network.id === currentId, now, this.loaded);
    }
    for (const [id, cluster] of this.clusters) {
      if (!ids.has(id)) {
        this.scene.remove(cluster.group);
        cluster.dispose();
        this.clusters.delete(id);
      }
    }

    // Arrange networks around the globe.
    const layout = layoutNetworks(
      [...this.clusters.values()].map((c) => ({ id: c.id, radius: c.radius })),
      currentId,
    );
    this.ringRadius = layout.ringRadius;
    let moved = false;
    for (const cluster of this.clusters.values()) {
      const p = layout.positions.get(cluster.id)!;
      if (cluster.group.position.x !== p.x || cluster.group.position.z !== p.z) {
        cluster.group.position.set(p.x, 0, p.z);
        cluster.reorient();
        moved = true;
      }
    }

    const signature = [...this.clusters.values()]
      .map((c) => `${c.id}:${c.current}:${c.radius}:${c.network.devices.some((d) => d.is_gateway)}`)
      .join("|");
    if (moved || signature !== this.uplinkSignature) {
      this.uplinkSignature = signature;
      this.rebuildUplinks();
    }

    // With a single network its name is already in the top bar.
    for (const c of this.clusters.values()) c.setLabelVisible(this.clusters.size > 1);

    this.syncUpstream();
    this.hitTargets = [this.globe.hit, ...this.upstream.hitTargets(), ...[...this.clusters.values()].flatMap((c) => c.hitTargets())];
    this.applySelection();

    // Fly to the current network the first time there is one to show
    // (on a fresh install that's only after the user has agreed and chosen).
    if (!this.loaded) {
      const target = this.clusters.get(currentId) ?? [...this.clusters.values()][0];
      if (target) {
        this.loaded = true;
        setTimeout(() => this.focusNetwork(target.id), 500);
      }
    }
  }

  /** Shows what lies beyond the current network's gateway. */
  setUpstream(data: UpstreamData | null): void {
    this.upstreamData = data;
    this.syncUpstream();
    this.hitTargets = [this.globe.hit, ...this.upstream.hitTargets(), ...[...this.clusters.values()].flatMap((c) => c.hitTargets())];
    this.applySelection();
  }

  private gatewayTop(cluster: Cluster): THREE.Vector3 | null {
    const gw = [...cluster.nodes.values()].find((n) => n.device.is_gateway);
    if (!gw) return null;
    return cluster.group.position.clone().add(new THREE.Vector3(0, cluster.topY + gw.model.height, 0));
  }

  private syncUpstream(): void {
    const data = this.upstreamData && this.upstreamData.networkId === this.currentId ? this.upstreamData : null;
    const cluster = this.clusters.get(this.currentId);
    this.upstream.sync(data, cluster ? this.gatewayTop(cluster) : null, new THREE.Vector3(0, 16, 0), this.globe.radius);
  }

  private rebuildUplinks(): void {
    for (const link of this.uplinks.splice(0)) {
      this.scene.remove(link.object);
      link.dispose();
    }
    const globeCentre = new THREE.Vector3(0, 16, 0);
    for (const cluster of this.clusters.values()) {
      const gw = [...cluster.nodes.values()].find((n) => n.device.is_gateway);
      if (!gw) continue;
      const from = cluster.group.position.clone().add(new THREE.Vector3(0, cluster.topY + gw.model.height, 0));
      const to = globeCentre.clone().add(from.clone().sub(globeCentre).normalize().multiplyScalar(this.globe.radius));
      const link = uplink(from, to, cluster.current);
      this.uplinks.push(link);
      this.scene.add(link.object);
    }
  }

  // ----------------------------------------------------------- selection

  select(selection: Selection | null, fly = true): void {
    this.selected = selection;
    this.applySelection();
    if (!fly || !selection) return;
    if (selection.kind === "device") this.focusDevice(selection.networkId, selection.deviceId);
    else if (selection.kind === "network") this.focusNetwork(selection.networkId);
    else if (selection.kind === "upstream") this.focusUpstream(selection.key);
    else this.overview();
  }

  private applySelection(): void {
    const sel = this.selected;
    const hov = this.hovered;
    for (const cluster of this.clusters.values()) {
      const netOn =
        (sel?.kind === "network" && sel.networkId === cluster.id) || (hov?.kind === "network" && hov.networkId === cluster.id);
      cluster.setPlatformHighlight(netOn);
      for (const node of cluster.nodes.values()) {
        const isSel = sel?.kind === "device" && sel.deviceId === node.device.id;
        const isHov = hov?.kind === "device" && hov.deviceId === node.device.id;
        node.link?.setHighlight(isSel || isHov);
        node.labelEl.classList.toggle("selected", isSel);
        node.labelEl.classList.toggle("hovered", isHov);
        node.model.root.scale.setScalar(isHov || isSel ? 1.08 : 1);
      }
    }
    for (const link of this.uplinks) link.setHighlight(sel?.kind === "internet" || hov?.kind === "internet");
    this.upstream.setHighlight(sel?.kind === "upstream" ? sel.key : hov?.kind === "upstream" ? hov.key : "");

    const node = sel?.kind === "device" ? this.clusters.get(sel.networkId)?.nodes.get(sel.deviceId) : undefined;
    this.selectionRing.visible = !!node;
    if (node) {
      node.root.getWorldPosition(this.selectionRing.position);
      this.selectionRing.position.y += 0.05;
    }
  }

  private setPointer(e: PointerEvent): void {
    const rect = this.renderer.domElement.getBoundingClientRect();
    this.pointer.set(((e.clientX - rect.left) / rect.width) * 2 - 1, -((e.clientY - rect.top) / rect.height) * 2 + 1);
  }

  private pick(): Selection | null {
    this.raycaster.setFromCamera(this.pointer, this.camera);
    const hit = this.raycaster.intersectObjects(this.hitTargets, false)[0];
    const data = hit?.object.userData;
    if (!data?.kind) return null;
    if (data.kind === "device") return { kind: "device", networkId: data.networkId, deviceId: data.deviceId };
    if (data.kind === "network") return { kind: "network", networkId: data.networkId };
    if (data.kind === "upstream") return { kind: "upstream", key: data.key };
    return { kind: "internet" };
  }

  private click(e: PointerEvent): void {
    if (!this.pointerDown) return;
    const moved = Math.hypot(e.clientX - this.pointerDown.x, e.clientY - this.pointerDown.y);
    this.pointerDown = null;
    if (moved > 5 || e.button !== 0) return;
    this.setPointer(e);
    const selection = this.pick();
    this.select(selection);
    this.events.onSelect(selection);
  }

  // -------------------------------------------------------------- camera

  private flyTo(pos: THREE.Vector3, target: THREE.Vector3, duration = 1.5): void {
    this.tween = {
      fromPos: this.camera.position.clone(),
      toPos: pos,
      fromTarget: this.controls.target.clone(),
      toTarget: target,
      start: this.now(),
      duration,
    };
  }

  private setShadowArea(centre: THREE.Vector3, size: number): void {
    this.sun.position.copy(centre).add(new THREE.Vector3(18, 36, 22));
    this.sun.target.position.copy(centre);
    const cam = this.sun.shadow.camera;
    cam.left = cam.bottom = -size;
    cam.right = cam.top = size;
    cam.near = 1;
    cam.far = 120;
    cam.updateProjectionMatrix();
  }

  focusNetwork(id: number): void {
    const cluster = this.clusters.get(id);
    if (!cluster) return;
    const centre = cluster.group.position.clone();
    const out = cluster.outward();
    const r = cluster.radius;
    this.setShadowArea(centre, r + 12);
    this.flyTo(
      centre.clone().addScaledVector(out, r * 1.45 + 6).add(new THREE.Vector3(0, r * 1.0 + 5, 0)),
      centre.clone().add(new THREE.Vector3(0, 0.8, 0)),
    );
  }

  focusDevice(networkId: number, deviceId: number): void {
    const cluster = this.clusters.get(networkId);
    const node = cluster?.nodes.get(deviceId);
    if (!cluster || !node) return;
    const p = node.root.getWorldPosition(new THREE.Vector3());
    let dir = p.clone().sub(cluster.group.position).setY(0);
    if (dir.lengthSq() < 0.01) dir = cluster.outward();
    dir.normalize();
    this.setShadowArea(cluster.group.position, cluster.radius + 12);
    this.flyTo(
      p.clone().addScaledVector(dir, 8).add(new THREE.Vector3(0, 5, 0)),
      p.clone().add(new THREE.Vector3(0, node.model.height * 0.5, 0)),
      1.2,
    );
  }

  focusUpstream(key: string): void {
    const p = this.upstream.position(key);
    if (!p) return;
    const out = p.clone().setY(0);
    if (out.lengthSq() < 0.01) out.set(0, 0, 1);
    out.normalize();
    this.flyTo(p.clone().addScaledVector(out, 14).add(new THREE.Vector3(0, 6, 0)), p, 1.3);
  }

  overview(): void {
    const r = this.ringRadius;
    this.flyTo(new THREE.Vector3(0, r * 1.1 + 30, r * 1.7 + 40), new THREE.Vector3(0, 4, 0), 1.8);
  }

  // --------------------------------------------------------------- frame

  private resize(): void {
    const w = this.container.clientWidth;
    const h = this.container.clientHeight;
    this.camera.aspect = w / h;
    this.camera.updateProjectionMatrix();
    this.renderer.setSize(w, h);
    this.composer.setSize(w, h);
    this.bloom.resolution.set(w, h);
    this.labels.setSize(w, h);
  }

  private frame(): void {
    const t = this.now();

    if (this.tween) {
      const k = ease(Math.min(1, (t - this.tween.start) / this.tween.duration));
      this.camera.position.lerpVectors(this.tween.fromPos, this.tween.toPos, k);
      this.controls.target.lerpVectors(this.tween.fromTarget, this.tween.toTarget, k);
      if (k >= 1) this.tween = null;
    }
    this.controls.update();

    this.globe.update(t);
    for (const cluster of this.clusters.values()) cluster.update(t);
    for (const link of this.uplinks) link.update(t);
    this.upstream.update(t);

    if (this.selectionRing.visible) {
      this.selectionRing.rotation.z = t * 0.8;
      this.selectionRing.scale.setScalar(1 + Math.sin(t * 3) * 0.04);
    }

    // Hover
    const hovered = this.pick();
    if (JSON.stringify(hovered) !== JSON.stringify(this.hovered)) {
      this.hovered = hovered;
      this.renderer.domElement.style.cursor = hovered ? "pointer" : "";
      this.applySelection();
    }

    // Device labels fade in as the camera gets close.
    const tmp = new THREE.Vector3();
    for (const cluster of this.clusters.values()) {
      for (const node of cluster.nodes.values()) {
        const d = this.camera.position.distanceTo(node.root.getWorldPosition(tmp));
        const pinned = node.device.is_gateway || node.device.is_self || node.labelEl.classList.contains("selected")
          || node.labelEl.classList.contains("hovered");
        const opacity = pinned ? (d < 90 ? 1 : 0) : Math.max(0, Math.min(1, (15 - d) / 5));
        node.labelEl.style.opacity = String(opacity);
        node.labelEl.style.visibility = opacity > 0.01 ? "visible" : "hidden";
      }
    }

    this.upstream.fadeLabels(this.camera);
    this.composer.render();
    this.labels.render(this.scene, this.camera);
  }
}
