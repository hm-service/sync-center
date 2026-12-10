import { ref } from "vue";

export type Route =
  | { name: "login" }
  | { name: "overview" }
  | { name: "namespace"; namespace: string }
  | { name: "device"; namespace: string; deviceId: string }
  | { name: "system" }
  | { name: "blobs" }
  | { name: "unknown" };

const NS_PREFIX = "/n/";

function decodeSegment(raw: string): string | null {
  if (raw === "") return null;
  try {
    return decodeURIComponent(raw);
  } catch {
    return null;
  }
}

function decodeNamespaceRoute(rest: string): Route {
  const parts = rest.split("/");
  if (parts.length === 1) {
    const namespace = decodeSegment(parts[0]);
    return namespace === null
      ? { name: "unknown" }
      : { name: "namespace", namespace };
  }
  if (parts.length === 3 && parts[1] === "d") {
    const namespace = decodeSegment(parts[0]);
    const deviceId = decodeSegment(parts[2]);
    if (namespace === null || deviceId === null) return { name: "unknown" };
    return { name: "device", namespace, deviceId };
  }
  return { name: "unknown" };
}

export function parseRoute(pathname: string): Route {
  if (pathname === "/login") return { name: "login" };
  if (pathname === "/") return { name: "overview" };
  if (pathname === "/system") return { name: "system" };
  if (pathname === "/system/blobs") return { name: "blobs" };
  if (pathname.startsWith(NS_PREFIX))
    return decodeNamespaceRoute(pathname.slice(NS_PREFIX.length));
  return { name: "unknown" };
}

export function namespacePath(namespace: string): string {
  return `${NS_PREFIX}${encodeURIComponent(namespace)}`;
}

export function devicePath(namespace: string, deviceId: string): string {
  return `${namespacePath(namespace)}/d/${encodeURIComponent(deviceId)}`;
}

export const route = ref<Route>(parseRoute(window.location.pathname));

// 只接管应用内的视图跳转，其余路径交还给浏览器。
export function navigate(path: string, replace = false): void {
  if (window.location.pathname === path) return;
  if (replace) window.history.replaceState(null, "", path);
  else window.history.pushState(null, "", path);
  route.value = parseRoute(path);
}

export function startRouter(): void {
  window.addEventListener("popstate", () => {
    route.value = parseRoute(window.location.pathname);
  });
}
