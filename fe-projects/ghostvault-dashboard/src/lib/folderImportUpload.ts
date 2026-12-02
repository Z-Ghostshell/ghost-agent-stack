import type { PutDocumentResponse } from "../api/types";
import type { ScannedFile } from "./folderImport";

export interface UploadResult {
  path: string;
  ok: boolean;
  status?: string;
  versionId?: string;
  error?: string;
}

export interface UploadProgress {
  completed: number;
  total: number;
  currentPath: string;
}

export interface UploadFolderOptions {
  files: ScannedFile[];
  upload: (
    file: ScannedFile,
    body: ArrayBuffer,
  ) => Promise<PutDocumentResponse>;
  concurrency?: number;
  onProgress?: (progress: UploadProgress) => void;
}

async function runPool<T>(
  items: T[],
  concurrency: number,
  fn: (item: T) => Promise<void>,
): Promise<void> {
  let index = 0;
  const workers = Array.from(
    { length: Math.min(concurrency, items.length) },
    async () => {
      while (index < items.length) {
        const i = index++;
        await fn(items[i]);
      }
    },
  );
  await Promise.all(workers);
}

export async function uploadFolderFiles(
  opts: UploadFolderOptions,
): Promise<UploadResult[]> {
  const { files, upload, concurrency = 4, onProgress } = opts;
  const toUpload = files.filter(
    (f) => f.selected && f.supported && !f.skipReason,
  );
  const results: UploadResult[] = new Array(toUpload.length);
  let completed = 0;

  await runPool(
    toUpload.map((file, idx) => ({ file, idx })),
    concurrency,
    async ({ file, idx }) => {
      onProgress?.({
        completed,
        total: toUpload.length,
        currentPath: file.vaultPath,
      });

      try {
        const body = await file.file.arrayBuffer();
        const res = await upload(file, body);
        results[idx] = {
          path: file.vaultPath,
          ok: true,
          status: res.status,
          versionId: res.version.ID,
        };
      } catch (e) {
        results[idx] = {
          path: file.vaultPath,
          ok: false,
          error: e instanceof Error ? e.message : "Upload failed",
        };
      }

      completed += 1;
      onProgress?.({
        completed,
        total: toUpload.length,
        currentPath: file.vaultPath,
      });
    },
  );

  return results;
}
