// Static and ambient parts of the world: the internet globe, network
// platforms, the floor grid and the starfield.
import * as THREE from "three";
import { colors } from "../theme";

export function starfield(): THREE.Points {
  const count = 2500;
  const pos = new Float32Array(count * 3);
  const col = new Float32Array(count * 3);
  const c = new THREE.Color();
  for (let i = 0; i < count; i++) {
    const r = 500 + Math.random() * 400;
    const theta = Math.random() * Math.PI * 2;
    const phi = Math.acos(Math.random() * 1.6 - 0.6); // mostly above the horizon
    pos.set([r * Math.sin(phi) * Math.cos(theta), r * Math.cos(phi), r * Math.sin(phi) * Math.sin(theta)], i * 3);
    c.setHSL(0.58 + Math.random() * 0.1, 0.5, 0.55 + Math.random() * 0.4);
    col.set([c.r, c.g, c.b], i * 3);
  }
  const geo = new THREE.BufferGeometry();
  geo.setAttribute("position", new THREE.BufferAttribute(pos, 3));
  geo.setAttribute("color", new THREE.BufferAttribute(col, 3));
  const mat = new THREE.PointsMaterial({
    size: 1.6, sizeAttenuation: false, vertexColors: true, transparent: true, opacity: 0.8, fog: false,
  });
  return new THREE.Points(geo, mat);
}

/** An endless floor with a grid that fades into the distance. */
export function floor(): THREE.Mesh {
  const mat = new THREE.ShaderMaterial({
    transparent: true,
    depthWrite: false,
    uniforms: { uColor: { value: new THREE.Color(0x2a4a7a) } },
    vertexShader: /* glsl */ `
      varying vec3 vWorld;
      void main() {
        vec4 w = modelMatrix * vec4(position, 1.0);
        vWorld = w.xyz;
        gl_Position = projectionMatrix * viewMatrix * w;
      }`,
    fragmentShader: /* glsl */ `
      uniform vec3 uColor;
      varying vec3 vWorld;
      float grid(vec2 p, float size) {
        vec2 g = abs(fract(p / size - 0.5) - 0.5) / fwidth(p / size);
        return 1.0 - min(min(g.x, g.y), 1.0);
      }
      void main() {
        float d = length(vWorld.xz);
        float fade = 1.0 - smoothstep(40.0, 260.0, d);
        float g = grid(vWorld.xz, 4.0) * 0.3 + grid(vWorld.xz, 20.0) * 0.45;
        gl_FragColor = vec4(uColor, g * fade * 0.4);
      }`,
  });
  const mesh = new THREE.Mesh(new THREE.PlaneGeometry(1200, 1200), mat);
  mesh.rotation.x = -Math.PI / 2;
  mesh.position.y = -0.02;
  mesh.renderOrder = -1;
  return mesh;
}

export interface Globe {
  group: THREE.Group;
  hit: THREE.Mesh;
  radius: number;
  update(t: number): void;
}

export function globe(): Globe {
  const radius = 4.5;
  const group = new THREE.Group();

  const core = new THREE.Mesh(
    new THREE.SphereGeometry(radius * 0.97, 64, 48),
    new THREE.MeshPhysicalMaterial({
      color: 0x06142a, roughness: 0.35, metalness: 0.3, emissive: 0x0a2a55, emissiveIntensity: 0.6,
      clearcoat: 1, transparent: true, opacity: 0.92,
    }),
  );
  group.add(core);

  // Latitude/longitude dots, like city lights on a planet.
  const dots: number[] = [];
  for (let lat = -80; lat <= 80; lat += 8) {
    const r = Math.cos((lat * Math.PI) / 180);
    const steps = Math.max(6, Math.round(48 * r));
    for (let i = 0; i < steps; i++) {
      const lon = (i / steps) * Math.PI * 2;
      if (Math.sin(lon * 3 + lat * 0.1) + Math.cos(lat * 0.2 + lon * 2) < -0.4) continue; // continents
      dots.push(
        radius * r * Math.cos(lon),
        radius * Math.sin((lat * Math.PI) / 180),
        radius * r * Math.sin(lon),
      );
    }
  }
  const dotGeo = new THREE.BufferGeometry();
  dotGeo.setAttribute("position", new THREE.Float32BufferAttribute(dots, 3));
  const dotMat = new THREE.PointsMaterial({ color: colors.uplink, size: 0.09, transparent: true, opacity: 0.9 });
  dotMat.color.multiplyScalar(1.6);
  const dotsMesh = new THREE.Points(dotGeo, dotMat);
  group.add(dotsMesh);

  const wire = new THREE.LineSegments(
    new THREE.WireframeGeometry(new THREE.IcosahedronGeometry(radius * 1.04, 2)),
    new THREE.LineBasicMaterial({ color: colors.uplink, transparent: true, opacity: 0.12 }),
  );
  group.add(wire);

  // Fresnel atmosphere.
  const atmosphere = new THREE.Mesh(
    new THREE.SphereGeometry(radius * 1.25, 64, 48),
    new THREE.ShaderMaterial({
      side: THREE.BackSide,
      transparent: true,
      depthWrite: false,
      blending: THREE.AdditiveBlending,
      uniforms: { uColor: { value: new THREE.Color(colors.uplink) } },
      vertexShader: /* glsl */ `
        varying vec3 vNormal;
        varying vec3 vView;
        void main() {
          vec4 mv = modelViewMatrix * vec4(position, 1.0);
          vNormal = normalize(normalMatrix * normal);
          vView = normalize(-mv.xyz);
          gl_Position = projectionMatrix * mv;
        }`,
      fragmentShader: /* glsl */ `
        uniform vec3 uColor;
        varying vec3 vNormal;
        varying vec3 vView;
        void main() {
          float rim = pow(1.0 - abs(dot(vNormal, vView)), 3.0);
          gl_FragColor = vec4(uColor, rim * 0.9);
        }`,
    }),
  );
  group.add(atmosphere);

  // Orbiting ring.
  const orbit = new THREE.Mesh(
    new THREE.TorusGeometry(radius * 1.6, 0.03, 8, 160),
    new THREE.MeshBasicMaterial({ color: colors.uplink, transparent: true, opacity: 0.35, toneMapped: false }),
  );
  orbit.rotation.x = Math.PI / 2.3;
  group.add(orbit);

  const hit = new THREE.Mesh(
    new THREE.SphereGeometry(radius * 1.2, 16, 12),
    new THREE.MeshBasicMaterial({ transparent: true, opacity: 0, depthWrite: false }),
  );
  hit.userData = { kind: "internet" };
  group.add(hit);

  return {
    group,
    hit,
    radius,
    update(t) {
      core.rotation.y = t * 0.05;
      dotsMesh.rotation.y = t * 0.05;
      wire.rotation.y = -t * 0.02;
      orbit.rotation.z = t * 0.1;
      group.position.y = 16 + Math.sin(t * 0.4) * 0.4;
    },
  };
}

export interface Platform {
  group: THREE.Group;
  top: THREE.Mesh;
  topY: number;
  setCurrent(current: boolean): void;
  setHighlight(on: boolean): void;
  update(t: number): void;
  dispose(): void;
}

/** The glowing disc each network's devices stand on. */
export function platform(radius: number): Platform {
  const group = new THREE.Group();
  const height = 0.4;
  const topY = height;

  const baseGeo = new THREE.CylinderGeometry(radius, radius * 1.02, height, 96);
  const baseMat = new THREE.MeshPhysicalMaterial({
    color: 0x0c1322, roughness: 0.4, metalness: 0.6, clearcoat: 0.6,
  });
  const base = new THREE.Mesh(baseGeo, baseMat);
  base.position.y = height / 2;
  group.add(base);

  const topGeo = new THREE.CircleGeometry(radius, 96);
  const topMat = new THREE.ShaderMaterial({
    transparent: true,
    uniforms: {
      uTime: { value: 0 },
      uRadius: { value: radius },
      uColor: { value: new THREE.Color(colors.uplink) },
      uStrength: { value: 0.5 },
    },
    vertexShader: /* glsl */ `
      varying vec2 vPos;
      void main() {
        vPos = position.xy;
        gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
      }`,
    fragmentShader: /* glsl */ `
      uniform float uTime;
      uniform float uRadius;
      uniform vec3 uColor;
      uniform float uStrength;
      varying vec2 vPos;
      void main() {
        float d = length(vPos) / uRadius;
        // concentric rings + radial spokes
        float rings = smoothstep(0.92, 1.0, fract(length(vPos) / 1.4)) * 0.25;
        float ang = atan(vPos.y, vPos.x);
        float spokes = smoothstep(0.985, 1.0, abs(cos(ang * 12.0))) * 0.12 * smoothstep(0.15, 0.4, d);
        // sweeping radar line
        float sweep = mod(ang - uTime * 0.6, 6.28318) / 6.28318;
        float radar = pow(1.0 - sweep, 6.0) * 0.25 + smoothstep(0.995, 1.0, 1.0 - sweep) * 0.4;
        float rim = smoothstep(0.9, 1.0, d) * 0.6;
        float centre = (1.0 - smoothstep(0.0, 0.35, d)) * 0.25;
        float glow = (rings * 0.5 + spokes * 0.6 + radar * 0.5 * uStrength + rim * 0.6 + centre * 0.4) * uStrength * 0.55;
        vec3 base = vec3(0.02, 0.035, 0.065);
        gl_FragColor = vec4(base + uColor * glow, 1.0);
      }`,
  });
  const top = new THREE.Mesh(topGeo, topMat);
  top.rotation.x = -Math.PI / 2;
  top.position.y = topY + 0.002;
  top.receiveShadow = true;
  group.add(top);

  const rimGeo = new THREE.TorusGeometry(radius, 0.06, 8, 160);
  const rimMat = new THREE.MeshBasicMaterial({ color: colors.uplink, toneMapped: false, transparent: true, opacity: 0.6 });
  const rim = new THREE.Mesh(rimGeo, rimMat);
  rim.rotation.x = Math.PI / 2;
  rim.position.y = topY;
  group.add(rim);

  let current = false;
  let highlight = false;
  const apply = () => {
    topMat.uniforms.uStrength.value = current ? 1 : 0.5;
    rimMat.opacity = highlight ? 1 : current ? 0.75 : 0.3;
    rimMat.color.set(colors.uplink).multiplyScalar(highlight ? 2.2 : current ? 1.2 : 0.8);
  };
  apply();

  return {
    group,
    top,
    topY,
    setCurrent: (c) => { current = c; apply(); },
    setHighlight: (h) => { highlight = h; apply(); },
    update: (t) => { topMat.uniforms.uTime.value = t; },
    dispose: () => {
      baseGeo.dispose(); baseMat.dispose(); topGeo.dispose(); topMat.dispose(); rimGeo.dispose(); rimMat.dispose();
    },
  };
}

/** Expanding rings that show the router broadcasting Wi-Fi. */
export function broadcastRings(color: number): { group: THREE.Group; update(t: number): void } {
  const group = new THREE.Group();
  const rings: THREE.Mesh[] = [];
  const geo = new THREE.RingGeometry(0.96, 1, 96);
  for (let i = 0; i < 3; i++) {
    const mat = new THREE.MeshBasicMaterial({
      color, transparent: true, depthWrite: false, side: THREE.DoubleSide, blending: THREE.AdditiveBlending, toneMapped: false,
    });
    const ring = new THREE.Mesh(geo, mat);
    ring.rotation.x = -Math.PI / 2;
    group.add(ring);
    rings.push(ring);
  }
  return {
    group,
    update(t) {
      rings.forEach((ring, i) => {
        const p = (t * 0.25 + i / rings.length) % 1;
        ring.scale.setScalar(1 + p * 9);
        (ring.material as THREE.MeshBasicMaterial).opacity = (1 - p) * 0.14;
      });
    },
  };
}
