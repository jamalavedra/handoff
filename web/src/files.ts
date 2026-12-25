// Files attached to tasks and notes: what the web app needs to know to send, show and link them.

export type FileParent = { task: string } | { note: string };
export type AttachedFile = { id: string; name: string; content_type: string };

// maxFileBytes matches the server's cap.
export const maxFileBytes = 10 * 1024 * 1024;

// What the file picker offers; the server decides by looking inside the file.
export const accept = "image/png,image/jpeg,image/gif,image/webp,.heic,.heif,.pdf,.doc,.docx,.xls,.xlsx,.ppt,.pptx,.odt,.ods,.odp,.txt,.md,.csv,.zip";
export const acceptImages = "image/png,image/jpeg,image/gif,image/webp,.heic,.heif";

export const fileUrl = (id: string) => `/api/files/${id}`;
export const isFileUrl = (url: string) => /^\/api\/files\//.test(url);
export const isImage = (f: { content_type: string }) => f.content_type.startsWith("image/");

// Photos from iPhones. Many systems don't know the type, so the name counts too.
export const isHeic = (f: { name: string; type: string }) => /^image\/hei[cf]/.test(f.type) || /\.hei[cf]$/i.test(f.name);
export const jpegName = (name: string) => `${name.replace(/\.hei[cf]$/i, "")}.jpg`;

// fileMarkdown is how a text points at a file: an image shows in it, anything else is a link.
export function fileMarkdown(f: AttachedFile): string {
  // A bracket in the name would end the label early.
  const label = f.name.replace(/\[/g, "(").replace(/\]/g, ")").replace(/\\/g, "");
  return `${isImage(f) ? "!" : ""}[${label}](${fileUrl(f.id)})`;
}

// withFiles is a message with the files it carries after its text.
export const withFiles = (body: string, files: AttachedFile[]) => [body.trim(), ...files.map(fileMarkdown)].filter(Boolean).join("\n\n");

// pastedFiles are the files of a paste. Copying from a document or a spreadsheet puts a picture of
// the text next to the text itself; then the text is what's meant.
export function pastedFiles(d: { files: ArrayLike<File>; types: readonly string[] } | null | undefined): File[] {
  if (!d || (d.types.includes("text/html") && d.types.includes("text/plain"))) return [];
  return Array.from(d.files);
}

export function sizeText(bytes: number): string {
  if (bytes < 1000) return `${bytes} B`;
  if (bytes < 999_500) return `${Math.round(bytes / 1000)} KB`;
  return `${(bytes / 1_000_000).toFixed(1)} MB`;
}
