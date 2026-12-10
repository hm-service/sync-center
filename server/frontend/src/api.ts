import { languageTag, t } from "./i18n";
import type {
  BlobPage,
  DeviceSummary,
  GcResult,
  LaneDetail,
  LaneSummary,
  Overview,
  Snapshot,
} from "./types";

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly detail: string;

  constructor(status: number, code: string, detail: string) {
    super(detail);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.detail = detail;
  }
}

export function errorText(cause: unknown): string {
  if (cause instanceof ApiError) return cause.message;
  if (cause instanceof Error) return cause.message;
  return String(cause);
}

let unauthorizedHandler: (() => void) | null = null;

export function setUnauthorizedHandler(handler: () => void): void {
  unauthorizedHandler = handler;
}

async function errorFrom(response: Response): Promise<ApiError> {
  let code = `HTTP_${response.status}`;
  let detail = t("app.error.request_failed", response.status);
  try {
    const body: unknown = await response.json();
    if (typeof body === "object" && body !== null) {
      const record = body as Record<string, unknown>;
      if (typeof record.code === "string") code = record.code;
      if (typeof record.detail === "string") detail = record.detail;
    }
  } catch {
    // 响应体不是 JSON 时保留状态码与会话文案兜底
  }
  return new ApiError(response.status, code, detail);
}

async function request<T>(
  method: string,
  path: string,
  body?: unknown,
): Promise<T> {
  const headers: Record<string, string> = { "Accept-Language": languageTag };
  const init: RequestInit = { method, credentials: "same-origin", headers };
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    init.body = JSON.stringify(body);
  }
  let response: Response;
  try {
    response = await fetch(path, init);
  } catch {
    throw new ApiError(0, "NETWORK", t("app.error.network"));
  }
  if (response.status === 401 && path !== "/api/admin/login")
    unauthorizedHandler?.();
  if (!response.ok) throw await errorFrom(response);
  if (response.status === 204) return undefined as T;
  const text = await response.text();
  return (text === "" ? undefined : JSON.parse(text)) as T;
}

const lanePath = (namespace: string, deviceId: string): string =>
  `/api/admin/lanes/${encodeURIComponent(namespace)}/${encodeURIComponent(deviceId)}`;

export const api = {
  login: (password: string) =>
    request<void>("POST", "/api/admin/login", { password }),
  logout: () => request<void>("POST", "/api/admin/logout"),
  overview: () => request<Overview>("GET", "/api/admin/overview"),
  devices: () =>
    request<{ devices: DeviceSummary[] | null }>("GET", "/api/admin/devices"),
  lanes: () =>
    request<{ lanes: LaneSummary[] | null }>("GET", "/api/admin/lanes"),
  lane: (namespace: string, deviceId: string) =>
    request<LaneDetail>("GET", lanePath(namespace, deviceId)),
  snapshot: (namespace: string, deviceId: string, seq: number) =>
    request<Snapshot>(
      "GET",
      `${lanePath(namespace, deviceId)}/snapshots/${seq}`,
    ),
  tag: (namespace: string, deviceId: string, name: string, seq: number) =>
    request<void>("POST", `${lanePath(namespace, deviceId)}/tags`, {
      name,
      seq,
    }),
  untag: (namespace: string, deviceId: string, name: string) =>
    request<void>(
      "DELETE",
      `${lanePath(namespace, deviceId)}/tags/${encodeURIComponent(name)}`,
    ),
  blobs: (offset: number, limit: number) =>
    request<BlobPage>(
      "GET",
      `/api/admin/blobs?offset=${offset}&limit=${limit}`,
    ),
  gc: () => request<GcResult>("POST", "/api/admin/gc"),
};
