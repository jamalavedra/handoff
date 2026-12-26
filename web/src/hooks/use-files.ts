import { useCallback, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { api, type Attachment } from "../lib";
import { isHeic, jpegName, maxFileBytes, type FileParent } from "../files";

// uploadFile attaches a file to a task or note. Browsers other than Safari can't show HEIC, so those
// photos go up as JPEG; the converter is megabytes, loaded only when there's one to convert.
async function uploadFile(parent: FileParent, file: File): Promise<Attachment> {
  let f = file;
  if (isHeic(file)) {
    try {
      const { heicTo } = await import("heic-to/csp");
      f = new File([await heicTo({ blob: file, type: "image/jpeg", quality: 0.9 })], jpegName(file.name), { type: "image/jpeg" });
    } catch {
      throw new Error(`Couldn't convert ${file.name}. Try it as a JPEG.`);
    }
  }
  if (f.size > maxFileBytes) throw new Error(`${f.name} is over 10 MB`);
  return api.post<Attachment>(`/api/uploads?${new URLSearchParams({ ...parent, name: f.name })}`, f);
}

const parentKey = (p: FileParent) => ("task" in p ? ["attachments", "task", p.task] : ["attachments", "note", p.note]);

export function useAttachments(parent: FileParent) {
  return useQuery({ queryKey: parentKey(parent), queryFn: () => api.tool<{ attachments: Attachment[] }>("list_attachments", parent) });
}

// useUpload attaches files right away, saying so when one doesn't make it. uploading names the ones
// on their way.
export function useUpload(parent: FileParent) {
  const qc = useQueryClient();
  const [uploading, setUploading] = useState<File[]>([]);
  const upload = async (file: File): Promise<Attachment | undefined> => {
    setUploading((u) => [...u, file]);
    try {
      const a = await uploadFile(parent, file);
      await qc.invalidateQueries({ queryKey: parentKey(parent) });
      return a;
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setUploading((u) => u.filter((x) => x !== file));
    }
  };
  return { upload, uploading };
}

export type PendingFile = { file: File; sent?: Attachment };

// usePendingFiles holds the files picked for a message until it's sent.
export function usePendingFiles() {
  const [files, setFiles] = useState<PendingFile[]>([]);
  const add = (fs: Iterable<File>) => setFiles((cur) => [...cur, ...Array.from(fs, (file) => ({ file }))]);
  const remove = useCallback((gone: PendingFile[]) => setFiles((cur) => cur.filter((f) => !gone.includes(f))), []);
  const clear = useCallback(() => setFiles([]), []);
  return { files, add, remove, clear };
}

// sendPending uploads a message's files. Each keeps what it became, so trying again after a failure
// doesn't attach it twice.
export const sendPending = (parent: FileParent, files: PendingFile[]) =>
  Promise.all(files.map(async (f) => (f.sent ??= await uploadFile(parent, f.file))));
