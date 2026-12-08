// The web of learned routes beyond the gateway: one faint curve for every
// step between two routers that packets were seen to take. Busier steps
// (shared by more routes) are brighter.
import * as THREE from "three";
import { colors } from "../theme";

export interface WebStep {
  from: THREE.Vector3;
  to: THREE.Vector3;
  count: number;
}

export class RouteWeb {
  readonly group = new THREE.Group();
  private lines?: THREE.LineSegments;
  private signature = "";
  private readonly mat = new THREE.LineBasicMaterial({
    vertexColors: true, transparent: true, opacity: 0.55, blending: THREE.AdditiveBlending, depthWrite: false, toneMapped: false,
  });

  set(steps: WebStep[]): void {
    const sig = steps.map((s) => `${s.from.toArray().join(",")}>${s.to.toArray().join(",")}:${s.count}`).join("|");
    if (sig === this.signature) return;
    this.signature = sig;
    if (this.lines) {
      this.group.remove(this.lines);
      this.lines.geometry.dispose();
      this.lines = undefined;
    }
    if (!steps.length) return;
    const pos: number[] = [];
    const col: number[] = [];
    const base = new THREE.Color(colors.hop);
    for (const s of steps) {
      const mid = s.from.clone().lerp(s.to, 0.5);
      mid.y += Math.max(2, s.from.distanceTo(s.to) * 0.18);
      const curve = new THREE.QuadraticBezierCurve3(s.from, mid, s.to);
      const pts = curve.getPoints(20);
      const k = Math.min(1, 0.25 + 0.15 * s.count);
      for (let i = 0; i + 1 < pts.length; i++) {
        pos.push(...pts[i].toArray(), ...pts[i + 1].toArray());
        col.push(base.r * k, base.g * k, base.b * k, base.r * k, base.g * k, base.b * k);
      }
    }
    const geo = new THREE.BufferGeometry();
    geo.setAttribute("position", new THREE.Float32BufferAttribute(pos, 3));
    geo.setAttribute("color", new THREE.Float32BufferAttribute(col, 3));
    this.lines = new THREE.LineSegments(geo, this.mat);
    this.group.add(this.lines);
  }

  dispose(): void {
    this.lines?.geometry.dispose();
    this.mat.dispose();
  }
}
