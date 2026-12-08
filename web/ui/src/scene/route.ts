// The traced route beyond the gateway, drawn as one glowing path from the
// local router through each router that answered, platform to platform.
import * as THREE from "three";
import { colors } from "../theme";

export class RoutePath {
  readonly group = new THREE.Group();
  private tube?: THREE.Mesh;
  private packets: THREE.Mesh[] = [];
  private curve?: THREE.CurvePath<THREE.Vector3>;
  private signature = "";
  private readonly mat = new THREE.MeshBasicMaterial({
    color: colors.hop, transparent: true, opacity: 0.75, blending: THREE.AdditiveBlending, depthWrite: false, toneMapped: false,
  });
  private readonly packetMat = new THREE.MeshBasicMaterial({ color: colors.hop, toneMapped: false });
  private readonly packetGeo = new THREE.SphereGeometry(0.16, 12, 8);

  /** Draws the path through points (local router first). Fewer than 2 points hides it. */
  set(points: THREE.Vector3[]): void {
    const sig = points.map((p) => p.toArray().map((v) => v.toFixed(2)).join(",")).join("|");
    if (sig === this.signature) return;
    this.signature = sig;
    this.clear();
    if (points.length < 2) return;
    const path = new THREE.CurvePath<THREE.Vector3>();
    for (let i = 0; i + 1 < points.length; i++) {
      const a = points[i];
      const b = points[i + 1];
      const mid = a.clone().lerp(b, 0.5);
      mid.y += Math.max(3, a.distanceTo(b) * 0.22);
      path.add(new THREE.QuadraticBezierCurve3(a, mid, b));
    }
    this.curve = path;
    const geo = new THREE.TubeGeometry(path, Math.max(64, points.length * 48), 0.09, 8, false);
    this.tube = new THREE.Mesh(geo, this.mat);
    this.group.add(this.tube);
    const count = Math.min(24, 4 + points.length * 2);
    for (let i = 0; i < count; i++) {
      const p = new THREE.Mesh(this.packetGeo, this.packetMat);
      p.userData.offset = i / count;
      this.packets.push(p);
      this.group.add(p);
    }
  }

  update(t: number): void {
    if (!this.curve) return;
    for (const p of this.packets) {
      p.position.copy(this.curve.getPointAt((p.userData.offset + t * 0.06) % 1));
    }
  }

  setHighlight(on: boolean): void {
    this.mat.opacity = on ? 1 : 0.75;
  }

  private clear(): void {
    if (this.tube) {
      this.group.remove(this.tube);
      this.tube.geometry.dispose();
      this.tube = undefined;
    }
    for (const p of this.packets) this.group.remove(p);
    this.packets = [];
    this.curve = undefined;
  }

  dispose(): void {
    this.clear();
    this.mat.dispose();
    this.packetMat.dispose();
    this.packetGeo.dispose();
  }
}
