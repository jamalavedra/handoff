import { useEffect, useRef, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { FileText, Paperclip, Trash2, X } from "lucide-react";
import { ago, api, type Attachment } from "../lib";
import { accept, fileUrl, isImage, sizeText, type FileParent } from "../files";
import { useAttachments, useUpload, type PendingFile } from "@/hooks/use-files";
import { useMe } from "../main";
import { ErrorText } from "./app";
import { ConfirmDialog } from "./settings";
import { Dialog, DialogContent, DialogDescription, DialogTitle, DialogTrigger } from "@/components/ui/dialog";

const iconButton = "flex shrink-0 items-center justify-center rounded-full text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none";

// FilePicker is a button that opens the system's file picker.
export function FilePicker({ label, className = `${iconButton} size-9`, onPick, children }: { label: string; className?: string; onPick: (files: File[]) => void; children: ReactNode }) {
  const input = useRef<HTMLInputElement>(null);
  return (
    <>
      <button type="button" aria-label={label} title={label} className={className} onClick={() => input.current?.click()}>{children}</button>
      <input
        ref={input} type="file" multiple hidden accept={accept}
        // Emptied, so the same file can be picked again.
        onChange={(e) => { onPick(Array.from(e.target.files ?? [])); e.target.value = ""; }}
      />
    </>
  );
}

// ImageView is a picture that opens at full size over the page.
export function ImageView({ src, name, className }: { src: string; name: string; className?: string }) {
  return (
    <Dialog>
      <DialogTrigger asChild>
        <button type="button" aria-label={`Open ${name || "image"}`} className="max-w-full shrink-0 cursor-zoom-in rounded-md focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none">
          <img src={src} alt={name} className={className} />
        </button>
      </DialogTrigger>
      <DialogContent className="w-auto max-w-[calc(100%-2rem)] rounded-2xl p-4 sm:max-w-[90vw]">
        <DialogTitle className="truncate pr-8 text-sm">{name || "Image"}</DialogTitle>
        <DialogDescription className="sr-only">The image at full size</DialogDescription>
        <img src={src} alt={name} className="mx-auto max-h-[80dvh] max-w-full rounded-md" />
      </DialogContent>
    </Dialog>
  );
}

// Attachments is the files of a task or note: open, download, delete, and add with the button or by
// dropping them anywhere on the page.
export function Attachments({ parent }: { parent: FileParent }) {
  const qc = useQueryClient();
  const me = useMe().data?.member;
  const q = useAttachments(parent);
  const { upload, uploading } = useUpload(parent);
  const [deleting, setDeleting] = useState<Attachment | null>(null);
  const [over, setOver] = useState(false);
  const add = useRef<(files: File[]) => void>(() => {});
  add.current = (files) => files.forEach((f) => void upload(f));
  useEffect(() => {
    const carriesFiles = (e: DragEvent) => !!e.dataTransfer?.types.includes("Files");
    const drag = (e: DragEvent) => { if (carriesFiles(e)) { e.preventDefault(); setOver(true); } };
    const leave = (e: DragEvent) => { if (!e.relatedTarget) setOver(false); };
    const drop = (e: DragEvent) => {
      setOver(false);
      // The editor and the chat take what's dropped on them.
      if (!carriesFiles(e) || e.defaultPrevented) return;
      e.preventDefault();
      add.current(Array.from(e.dataTransfer!.files));
    };
    document.addEventListener("dragover", drag);
    document.addEventListener("dragleave", leave);
    document.addEventListener("drop", drop);
    return () => {
      document.removeEventListener("dragover", drag);
      document.removeEventListener("dragleave", leave);
      document.removeEventListener("drop", drop);
    };
  }, []);
  const files = q.data?.attachments ?? [];
  return (
    <section aria-label="Attachments" className="mb-6">
      <ErrorText error={q.error} />
      <ul className="flex flex-col gap-1">
        {files.map((f) => (
          <li key={f.id} className="group/file -mx-2 flex items-center gap-3 rounded-lg px-2 py-1.5 hover:bg-muted">
            {isImage(f)
              ? <ImageView src={fileUrl(f.id)} name={f.name} className="size-9 rounded-md bg-muted object-cover" />
              : <span className="flex size-9 shrink-0 items-center justify-center rounded-md bg-accent text-muted-foreground"><FileText className="size-4" /></span>}
            <div className="min-w-0 flex-1">
              <a href={fileUrl(f.id)} download={f.name} className="block truncate rounded text-sm font-medium hover:underline focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none">{f.name}</a>
              <span className="block truncate text-xs text-muted-foreground">{sizeText(f.size)} · {f.created_by?.name ?? "Someone"} · {ago(f.created_at)}</span>
            </div>
            {(f.created_by?.id === me?.id || me?.role === "admin") && (
              <button type="button" aria-label={`Delete ${f.name}`} title="Delete" onClick={() => setDeleting(f)} className={`${iconButton} size-8 opacity-0 group-hover/file:opacity-100 hover:text-red-600 focus-visible:opacity-100 pointer-coarse:opacity-100`}>
                <Trash2 className="size-4" />
              </button>
            )}
          </li>
        ))}
        {uploading.map((f, i) => <li key={`${f.name}-${i}`} role="status" className="animate-pulse py-1.5 text-sm text-muted-foreground">Uploading {f.name}…</li>)}
      </ul>
        <FilePicker label="Attach files" onPick={(fs) => add.current(fs)} className={`-ml-2 flex h-8 items-center gap-2 rounded-full px-2 text-[13px] transition-colors hover:bg-accent hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none ${over ? "bg-accent text-foreground ring-2 ring-ring/50" : "text-muted-foreground"}`}>
          <Paperclip className="size-4" />{over ? "Drop to attach" : "Attach files"}
        </FilePicker>
      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => { if (!o) setDeleting(null); }}
        title="Delete this file?"
        description={`${deleting?.name ?? "It"} is deleted for everyone and can't be brought back. Text and messages that show it lose it too.`}
        confirmLabel="Delete"
        pendingLabel="Deleting…"
        onConfirm={() => api.tool("delete_attachment", { id: deleting?.id }).then(() => qc.invalidateQueries({ queryKey: ["attachments"] }))}
      />
    </section>
  );
}

// PendingFiles sits above the composer: the files the next message will carry.
export function PendingFiles({ files, sending, onRemove }: { files: PendingFile[]; sending: boolean; onRemove: (f: PendingFile) => void }) {
  if (!files.length) return null;
  return (
    <ul aria-label="Files to send" className="flex w-full basis-full flex-wrap gap-1 pt-1">
      {files.map((f, i) => (
        <li key={`${f.file.name}-${i}`} className={`flex max-w-full items-center gap-1 rounded-full bg-accent py-0.5 pr-0.5 pl-2.5 text-xs ${sending ? "animate-pulse" : ""}`}>
          <Paperclip className="size-3 shrink-0 text-muted-foreground" />
          <span className="truncate">{f.file.name}</span>
          <button type="button" disabled={sending} onClick={() => onRemove(f)} aria-label={`Remove ${f.file.name}`} className="flex size-6 shrink-0 items-center justify-center rounded-full text-muted-foreground hover:bg-foreground/10 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none">
            <X className="size-3" />
          </button>
        </li>
      ))}
    </ul>
  );
}
