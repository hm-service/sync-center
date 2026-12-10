// 管理面接口的响应形状。

export interface Overview {
  devices: number;
  lanes: number;
  snapshots: number;
  blobs: number;
  blobBytes: number;
  activeGc: boolean;
}

export interface DeviceSummary {
  deviceId: string;
  pubkey: string;
  lanes: number;
}

export interface LaneSummary {
  namespace: string;
  deviceId: string;
  ref: string;
  pubkey: string;
  head: number;
  snapshots: number;
  bytes: number;
  tags: Record<string, number> | null;
  createdAt: number;
  updatedAt: number;
}

export interface SnapshotMeta {
  seq: number;
  createdAt: number;
  parent: number;
  totalBytes: number;
  fileCount?: number;
}

export interface SnapshotFile {
  path: string;
  sha256: string;
  size: number;
  mode: number;
  mtime: number;
}

export interface Snapshot extends SnapshotMeta {
  files: SnapshotFile[] | null;
}

export interface BlobInfo {
  sha256: string;
  size: number;
}

export interface BlobPage {
  blobs: BlobInfo[] | null;
  total: number;
  offset: number;
  limit: number;
}

export interface GcResult {
  removed: number;
  durationMs: number;
}

export interface LaneDetail {
  lane: LaneSummary;
  recent: SnapshotMeta[] | null;
}
