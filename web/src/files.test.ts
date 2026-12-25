import { test } from "node:test";
import assert from "node:assert/strict";
import { fileMarkdown, isFileUrl, isHeic, jpegName, pastedFiles, sizeText, withFiles } from "./files.ts";

const png = { id: "1", name: "shot.png", content_type: "image/png" };
const pdf = { id: "2", name: "plan [v2].pdf", content_type: "application/pdf" };

test("an image shows in the text, another file is a link", () => {
  assert.equal(fileMarkdown(png), "![shot.png](/api/files/1)");
  assert.equal(fileMarkdown(pdf), "[plan (v2).pdf](/api/files/2)");
});

test("a message carries its files after its text, or alone", () => {
  assert.equal(withFiles(" look \n", [png, pdf]), "look\n\n![shot.png](/api/files/1)\n\n[plan (v2).pdf](/api/files/2)");
  assert.equal(withFiles("", [png]), "![shot.png](/api/files/1)");
  assert.equal(withFiles("just text", []), "just text");
});

test("only the workspace's own files count as files", () => {
  assert.ok(isFileUrl("/api/files/1"));
  for (const u of ["/tasks/1", "https://evil.test/api/files/1", "//evil.test/api/files/1"]) assert.ok(!isFileUrl(u));
});

test("HEIC photos are known by type or name, and become .jpg", () => {
  assert.ok(isHeic({ name: "IMG_1.HEIC", type: "" }));
  assert.ok(isHeic({ name: "photo", type: "image/heif" }));
  assert.ok(!isHeic({ name: "heic.png", type: "image/png" }));
  assert.equal(jpegName("IMG_1.HEIC"), "IMG_1.jpg");
  assert.equal(jpegName("photo"), "photo.jpg");
});

test("a pasted picture is a file; copied document text isn't", () => {
  const files = [new File(["x"], "image.png")];
  assert.equal(pastedFiles({ files, types: ["Files"] }).length, 1);
  assert.equal(pastedFiles({ files, types: ["text/html", "Files"] }).length, 1); // copied from a web page
  assert.equal(pastedFiles({ files, types: ["text/plain", "text/html", "Files"] }).length, 0);
  assert.equal(pastedFiles(null).length, 0);
});

test("sizes read in B, KB and MB", () => {
  assert.deepEqual([0, 999, 1000, 999_499, 999_500, 10_485_760].map(sizeText), ["0 B", "999 B", "1 KB", "999 KB", "1.0 MB", "10.5 MB"]);
});
