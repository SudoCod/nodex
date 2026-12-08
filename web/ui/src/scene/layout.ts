import type { Device } from "../api";
import { typeOrder } from "../theme";

export interface DeviceLayout {
  positions: Map<number, { x: number; z: number }>;
  radius: number;
}

const FIRST_RING = 4.6;
const RING_GAP = 2.8;
const SPACING = 2.5; // arc distance between neighbours on a ring

function ipValue(ip: string): number {
  return ip.split(".").reduce((acc, part) => acc * 256 + (Number(part) || 0), 0);
}

/**
 * Places the gateway at the centre and the other devices on concentric
 * rings, grouped by type so similar devices sit together. Wired
 * infrastructure goes on the inner rings, closest to the router.
 */
export function layoutDevices(devices: Device[]): DeviceLayout {
  const positions = new Map<number, { x: number; z: number }>();
  const gateway = devices.find((d) => d.is_gateway);
  if (gateway) positions.set(gateway.id, { x: 0, z: 0 });

  const rank = (d: Device) => {
    const i = typeOrder.indexOf(d.type);
    return i < 0 ? typeOrder.length : i;
  };
  const others = devices
    .filter((d) => d !== gateway)
    .sort((a, b) => rank(a) - rank(b) || ipValue(a.ip) - ipValue(b.ip));

  let ring = 0;
  let index = 0;
  let radius = FIRST_RING;
  let capacity = Math.max(6, Math.floor((2 * Math.PI * radius) / SPACING));
  // Fill rings evenly: the last ring spreads its devices around the full circle.
  for (let i = 0; i < others.length; i++) {
    if (index >= capacity) {
      ring++;
      index = 0;
      radius = FIRST_RING + ring * RING_GAP;
      capacity = Math.max(6, Math.floor((2 * Math.PI * radius) / SPACING));
    }
    const remaining = others.length - (i - index);
    const onThisRing = Math.min(capacity, remaining);
    const angle = (index / onThisRing) * Math.PI * 2 + ring * 0.37 + Math.PI / 2;
    positions.set(others[i].id, { x: Math.cos(angle) * radius, z: Math.sin(angle) * radius });
    index++;
  }
  const outer = others.length ? radius : 0;
  return { positions, radius: Math.max(6.5, outer + 2.6) };
}

/**
 * Places networks on a circle around the internet globe at the origin.
 * The current network goes in front (towards +z, where the camera starts).
 */
export function layoutNetworks(
  networks: { id: number; radius: number }[],
  currentId: number,
  minRing = 30,
  startAngle = Math.PI / 2,
): { positions: Map<number, { x: number; z: number }>; ringRadius: number } {
  const ordered = [...networks].sort((a, b) => (a.id === currentId ? -1 : b.id === currentId ? 1 : a.id - b.id));
  const circumference = ordered.reduce((sum, n) => sum + n.radius * 2 + 10, 0);
  const ringRadius = Math.max(minRing, circumference / (2 * Math.PI), (ordered[0]?.radius ?? 0) + 20);
  const positions = new Map<number, { x: number; z: number }>();
  let angle = startAngle;
  ordered.forEach((n, i) => {
    if (i > 0) {
      const prev = ordered[i - 1];
      angle += ((prev.radius + n.radius + 10) / circumference) * Math.PI * 2;
    }
    positions.set(n.id, { x: Math.cos(angle) * ringRadius, z: Math.sin(angle) * ringRadius });
  });
  return { positions, ringRadius };
}
