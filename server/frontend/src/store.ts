import { computed, reactive } from "vue";
import { api, errorText } from "./api";
import type { DeviceSummary, LaneSummary, Overview } from "./types";

// 面板的数据只有一份：车道、设备与统计。namespace 是车道的聚合视角。
export const state = reactive({
  overview: null as Overview | null,
  lanes: [] as LaneSummary[],
  devices: [] as DeviceSummary[],
  loaded: false,
  loading: false,
  error: "",
});

export interface NamespaceSummary {
  name: string;
  lanes: LaneSummary[];
  snapshots: number;
  bytes: number;
  updatedAt: number;
}

export async function refresh(): Promise<void> {
  state.loading = true;
  try {
    const [overview, lanes, devices] = await Promise.all([
      api.overview(),
      api.lanes(),
      api.devices(),
    ]);
    state.overview = overview;
    state.lanes = lanes.lanes ?? [];
    state.devices = devices.devices ?? [];
    state.loaded = true;
    state.error = "";
  } catch (cause) {
    state.error = errorText(cause);
  } finally {
    state.loading = false;
  }
}

export const namespaces = computed<NamespaceSummary[]>(() => {
  const groups = new Map<string, NamespaceSummary>();
  for (const lane of state.lanes) {
    let group = groups.get(lane.namespace);
    if (group === undefined) {
      group = {
        name: lane.namespace,
        lanes: [],
        snapshots: 0,
        bytes: 0,
        updatedAt: 0,
      };
      groups.set(lane.namespace, group);
    }
    group.lanes.push(lane);
    group.snapshots += lane.snapshots;
    group.bytes += lane.bytes;
    group.updatedAt = Math.max(group.updatedAt, lane.updatedAt);
  }
  for (const group of groups.values()) {
    group.lanes.sort((left, right) =>
      left.deviceId.localeCompare(right.deviceId),
    );
  }
  return [...groups.values()].sort(
    (left, right) =>
      right.updatedAt - left.updatedAt || left.name.localeCompare(right.name),
  );
});

export function namespaceOf(name: string): NamespaceSummary | null {
  return namespaces.value.find((item) => item.name === name) ?? null;
}
