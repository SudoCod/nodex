import type { DeviceType } from "./api";

/** Accent colour per device type, used for glows, rings and the legend. */
export const typeColor: Record<DeviceType, number> = {
  router: 0x38e1ff,
  access_point: 0x4fd1c5,
  laptop: 0x6c8cff,
  desktop: 0x8a7dff,
  phone: 0xc17bff,
  tablet: 0xe07bff,
  tv: 0xff6fae,
  printer: 0xffb84d,
  speaker: 0x37e0a8,
  camera: 0xff5d5d,
  console: 0xff8a3d,
  nas: 0xf5d547,
  iot: 0x7ee05a,
  server: 0xff8fb8,
  unknown: 0x9aa4b8,
};

export const typeOrder: DeviceType[] = [
  "access_point", "nas", "desktop", "laptop", "tv", "console", "printer",
  "phone", "tablet", "speaker", "camera", "iot", "server", "unknown",
];

export const typeName: Record<DeviceType, string> = {
  router: "Router",
  access_point: "Access point",
  laptop: "Laptop",
  desktop: "Desktop",
  phone: "Phone",
  tablet: "Tablet",
  tv: "TV / media",
  printer: "Printer",
  speaker: "Speaker",
  camera: "Camera",
  console: "Console",
  nas: "NAS",
  iot: "Smart device",
  server: "Internet server",
  unknown: "Unknown",
};

export const colors = {
  background: 0x05070d,
  fog: 0x05070d,
  wifi: 0x55c8ff,
  wired: 0xffc069,
  unknownLink: 0x7c8599,
  uplink: 0x38e1ff,
  // The two sides of the map: your local networks, and everything beyond
  // the gateway (organisations' networks on the internet).
  local: 0x38e1ff,
  global: 0xff5fa2,
  // Beyond the gateway: routers on the route, DNS servers, remote networks.
  hop: 0x7cf0c8,
  dns: 0xb48cff,
  remote: 0xff8fb8,
  online: 0x3ddc84,
  offline: 0x4a5160,
  selection: 0xffffff,
};

export function hex(c: number): string {
  return "#" + c.toString(16).padStart(6, "0");
}
