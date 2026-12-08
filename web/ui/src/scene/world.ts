// The 3D world: renderer, camera, post-processing, picking and camera moves.
import * as THREE from "three";
import { OrbitControls } from "three/examples/jsm/controls/OrbitControls.js";
import { RoomEnvironment } from "three/examples/jsm/environments/RoomEnvironment.js";
import { EffectComposer } from "three/examples/jsm/postprocessing/EffectComposer.js";
import { OutputPass } from "three/examples/jsm/postprocessing/OutputPass.js";
import { RenderPass } from "three/examples/jsm/postprocessing/RenderPass.js";
import { UnrealBloomPass } from "three/examples/jsm/postprocessing/UnrealBloomPass.js";
import { CSS2DRenderer } from "three/examples/jsm/renderers/CSS2DRenderer.js";
import type { Graph, Network, RemoteHostInfo, RemoteLink } from "../api";
import { colors } from "../theme";
import { Cluster } from "./cluster";
import { layoutNetworks } from "./layout";
import { uplink, type Link } from "./links";
import { floor, globe, starfield } from "./scenery";
import { RoutePath } from "./route";
import { TRANSIT_ID } from "../remote";
import { RouteWeb, type WebStep } from "./web";
import { TransitLayer } from "./transit";

export type Selection =
  | { kind: "device"; networkId: number; deviceId: number }
  | { kind: "network"; networkId: number }
  | { kind: "internet" };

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

/** Organisations beyond the gateway float this high above the local networks. */
const REMOTE_HEIGHT = 14;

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
  private readonly route = new RoutePath();
  private readonly web = new RouteWeb();
  private readonly transit = new TransitLayer();
  private links: RemoteLink[] = [];
  private remote: Network[] = [];
  private graph: Graph | null = null;
  private currentId = 0;
  private remoteRing = 0;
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

    this.scene.add(starfield(), floor(), this.globe.group, this.route.group, this.web.group, this.transit.group);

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

  /** Organisations beyond the gateway, drawn like networks on an outer, raised ring. */
  setRemote(networks: Network[], links: RemoteLink[] = [], transit: Network | null = null): void {
    this.remote = networks;
    this.links = links;
    this.transit.sync(transit);
    if (this.graph) this.update(this.graph);
  }

  update(graph: Graph): void {
    this.graph = graph;
    const now = this.now();
    const currentId = graph.status.current_network_id;
    this.currentId = currentId;
    const all = [...graph.networks, ...this.remote];
    const ids = new Set(all.map((n) => n.id));

    for (const network of all) {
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

    // Arrange local networks around the globe, and the organisations
    // beyond the gateway on a wider ring above them.
    const local = [...this.clusters.values()].filter((c) => c.id > 0);
    const far = [...this.clusters.values()].filter((c) => c.id < 0);
    const layout = layoutNetworks(local.map((c) => ({ id: c.id, radius: c.radius })), currentId);
    this.ringRadius = layout.ringRadius;
    const farLayout = layoutNetworks(far.map((c) => ({ id: c.id, radius: c.radius })), 0, layout.ringRadius + 45, -Math.PI / 2);
    this.remoteRing = far.length ? farLayout.ringRadius : 0;
    let moved = false;
    for (const cluster of this.clusters.values()) {
      const p = (cluster.id < 0 ? farLayout : layout).positions.get(cluster.id)!;
      const y = cluster.id < 0 ? REMOTE_HEIGHT : 0;
      const pos = cluster.group.position;
      if (pos.x !== p.x || pos.y !== y || pos.z !== p.z) {
        pos.set(p.x, y, p.z);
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
    for (const c of this.clusters.values()) c.setLabelVisible(c.id < 0 || local.length > 1);

    this.layoutTransit(layout.ringRadius, farLayout.ringRadius);
    this.updateRoute();
    this.hitTargets = [this.globe.hit, ...this.transit.hitTargets(), ...[...this.clusters.values()].flatMap((c) => c.hitTargets())];
    this.applySelection();

    // Fly to the current network the first time there is one to show
    // (on a fresh install that's only after the user has agreed and chosen).
    if (!this.loaded) {
      const target = this.clusters.get(currentId) ?? local[0];
      if (target) {
        this.loaded = true;
        setTimeout(() => this.focusNetwork(target.id), 500);
      }
    }
  }

  private gatewayTop(cluster: Cluster): THREE.Vector3 | null {
    const gw = [...cluster.nodes.values()].find((n) => n.device.is_gateway);
    if (!gw) return null;
    return cluster.group.position.clone().add(new THREE.Vector3(0, cluster.topY + gw.model.height, 0));
  }

  /** Where a route point is drawn: a local router ("gateway:<id>") or a remote host by IP. */
  /**
   * Places each transit router along the routes it's on: between the
   * nearest identified points before and after it on each route, at its
   * step's share of the way, on the transit layer's height. A router on
   * several routes sits at the average.
   */
  private layoutTransit(localRing: number, remoteRing: number): void {
    const transitIPs = new Set(this.transit.nodes.keys());
    if (!transitIPs.size) {
      this.transit.setRing(0, 0);
      return;
    }
    const chains: string[][] = [];
    const defaultPath: { hop: number; ip: string }[] = [];
    const hosts = [...this.clusters.values()].filter((c) => c.id < 0).flatMap((c) => c.network.remote?.hosts ?? []);
    for (const h of [...hosts, ...(this.transit.network?.remote?.hosts ?? [])]) {
      if (h.route?.length) {
        const local = h.networks.find((n) => this.clusters.has(n)) ?? this.currentId;
        chains.push([`gateway:${local}`, ...h.route, h.ip]);
      }
      if (h.hop && h.networks.includes(this.currentId)) defaultPath.push({ hop: h.hop, ip: h.ip });
    }
    if (defaultPath.length) {
      defaultPath.sort((a, b) => a.hop - b.hop);
      chains.push([`gateway:${this.currentId}`, ...defaultPath.map((h) => h.ip)]);
    }

    const sum = new Map<string, { p: THREE.Vector3; n: number }>();
    for (const chain of chains) {
      for (let i = 0; i < chain.length; i++) {
        if (!transitIPs.has(chain[i])) continue;
        let j = i - 1;
        while (j >= 0 && transitIPs.has(chain[j])) j--;
        let k = i + 1;
        while (k < chain.length && transitIPs.has(chain[k])) k++;
        const a = j >= 0 ? this.pointFor(chain[j], false) : null;
        const b = k < chain.length ? this.pointFor(chain[k], false) : null;
        let p: THREE.Vector3 | null = null;
        if (a && b) p = a.clone().lerp(b, (i - j) / (k - j));
        else if (a) p = a.clone().multiplyScalar(1.4);
        else if (b) p = b.clone().multiplyScalar(0.7);
        if (!p) continue;
        const e = sum.get(chain[i]) ?? { p: new THREE.Vector3(), n: 0 };
        e.p.add(p);
        e.n++;
        sum.set(chain[i], e);
      }
    }
    const height = REMOTE_HEIGHT / 2;
    const ring = remoteRing ? (localRing + remoteRing) / 2 : localRing + 20;
    const ips = [...transitIPs].sort();
    const pos = ips.map((ip, i) => {
      const e = sum.get(ip);
      if (e) return e.p.divideScalar(e.n).setY(0);
      // On no known route: spread around the layer's ring.
      const a = (i / ips.length) * Math.PI * 2;
      return new THREE.Vector3(Math.cos(a) * ring, 0, Math.sin(a) * ring);
    });
    // Push routers that ended up close together apart, so each one and its
    // label can be read. A few rounds of pairwise separation are enough.
    const minGap = 3.2;
    for (let round = 0; round < 12; round++) {
      let moved = false;
      for (let a = 0; a < pos.length; a++) {
        for (let b = a + 1; b < pos.length; b++) {
          const d = pos[b].clone().sub(pos[a]);
          let len = d.length();
          if (len >= minGap) continue;
          if (len < 1e-3) {
            d.set(Math.cos(b * 2.4), 0, Math.sin(b * 2.4));
            len = 1;
          }
          const push = d.normalize().multiplyScalar((minGap - len) / 2);
          pos[a].sub(push);
          pos[b].add(push);
          moved = true;
        }
      }
      if (!moved) break;
    }
    ips.forEach((ip, i) => this.transit.place(ip, pos[i].setY(height)));
    this.transit.setRing(height, ring);
  }

  private pointFor(id: string, includeTransit = true): THREE.Vector3 | null {
    if (includeTransit) {
      const t = this.transit.top(id);
      if (t) return t;
    }
    if (id.startsWith("gateway:")) {
      const c = this.clusters.get(Number(id.slice(8)));
      return c ? this.gatewayTop(c) : null;
    }
    for (const c of this.clusters.values()) {
      if (c.id >= 0) continue;
      const node = [...c.nodes.values()].find((n) => n.device.ip === id);
      if (node) {
        const p = node.root.getWorldPosition(new THREE.Vector3());
        p.y += node.model.height + 0.2;
        return p;
      }
    }
    return null;
  }

  /**
   * The web of learned routes, and one highlighted route: to the selected
   * remote host if it has one, otherwise the current network's way out.
   */
  private updateRoute(): void {
    const steps: WebStep[] = [];
    for (const l of this.links) {
      const from = this.pointFor(l.from);
      const to = this.pointFor(l.to);
      if (from && to) steps.push({ from, to, count: l.count });
    }
    this.web.set(steps);

    const sel = this.selected;
    let host: RemoteHostInfo | undefined;
    if (sel?.kind === "device" && sel.networkId === TRANSIT_ID) {
      const ip = [...this.transit.nodes.values()].find((n) => n.device.id === sel.deviceId)?.device.ip;
      host = this.transit.network?.remote?.hosts.find((h) => h.ip === ip);
    } else if (sel?.kind === "device" && sel.networkId < 0) {
      host = this.clusters.get(sel.networkId)?.network.remote?.hosts.find((h) => [...(this.clusters.get(sel.networkId)?.nodes.values() ?? [])]
        .some((n) => n.device.id === sel.deviceId && n.device.ip === h.ip));
    }
    let ids: string[] = [];
    if (host?.route?.length || host?.hop) {
      ids = [`gateway:${this.currentId}`, ...(host.route ?? []), host.ip];
    } else {
      const hops: { hop: number; ip: string }[] = [];
      for (const c of this.clusters.values()) {
        for (const h of c.network.remote?.hosts ?? []) {
          if (h.hop && h.networks.includes(this.currentId)) hops.push({ hop: h.hop, ip: h.ip });
        }
      }
      hops.sort((a, b) => a.hop - b.hop);
      if (hops.length) ids = [`gateway:${this.currentId}`, ...hops.map((h) => h.ip)];
    }
    const pts = ids.map((id) => this.pointFor(id)).filter((p): p is THREE.Vector3 => !!p);
    this.route.set(pts.length >= 2 ? pts : []);
  }

  private rebuildUplinks(): void {
    for (const link of this.uplinks.splice(0)) {
      this.scene.remove(link.object);
      link.dispose();
    }
    const globeCentre = new THREE.Vector3(0, 16, 0);
    for (const cluster of this.clusters.values()) {
      const from = this.gatewayTop(cluster);
      if (!from) continue;
      const to = globeCentre.clone().add(from.clone().sub(globeCentre).normalize().multiplyScalar(this.globe.radius));
      const active = cluster.id < 0 ? cluster.network.devices.some((d) => d.online && !d.is_gateway) : cluster.current;
      const link = uplink(from, to, active, cluster.id < 0 ? colors.global : colors.local);
      this.uplinks.push(link);
      this.scene.add(link.object);
    }
  }

  // ----------------------------------------------------------- selection

  select(selection: Selection | null, fly = true): void {
    this.selected = selection;
    this.applySelection();
    this.updateRoute();
    if (!fly || !selection) return;
    if (selection.kind === "device") this.focusDevice(selection.networkId, selection.deviceId);
    else if (selection.kind === "network") this.focusNetwork(selection.networkId);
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
    this.route.setHighlight(sel?.kind === "internet" || hov?.kind === "internet");
    this.transit.setHighlight(
      sel?.kind === "device" && sel.networkId === TRANSIT_ID ? sel.deviceId : null,
      hov?.kind === "device" && hov.networkId === TRANSIT_ID ? hov.deviceId : null,
    );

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
    if (id === TRANSIT_ID) return this.overview();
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
    if (networkId === TRANSIT_ID) {
      const n = [...this.transit.nodes.values()].find((x) => x.device.id === deviceId);
      if (!n) return;
      // From the globe's side and a little above: the organisations'
      // raised platforms are further out, so nothing blocks the view.
      const p = n.root.position.clone();
      const out = p.clone().setY(0).normalize();
      this.flyTo(p.clone().addScaledVector(out, -15).add(new THREE.Vector3(0, 6, 0)), p, 1.2);
      return;
    }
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

  overview(): void {
    const r = Math.max(this.ringRadius, this.remoteRing * 0.8);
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
    this.transit.update(t);
    this.route.update(t);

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

    this.transit.fadeLabels(this.camera);
    this.composer.render();
    this.labels.render(this.scene, this.camera);
  }
}
