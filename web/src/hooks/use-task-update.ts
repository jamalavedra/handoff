import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import type { Task } from "../lib";
import { changedText, inversePatch, type TaskPatch } from "../undo";
import { markLocal, remember, saveTask } from "../components/feedback";

// useTaskUpdate edits one task from a list, and puts the change on the ⌘Z history.
export function useTaskUpdate() {
  const qc = useQueryClient();
  return async (t: Task, patch: TaskPatch) => {
    markLocal(t.id);
    const back = inversePatch(t, patch);
    try {
      await saveTask(t.id, patch);
      remember(changedText(back), () => saveTask(t.id, back), () => saveTask(t.id, patch));
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    }
    await qc.invalidateQueries();
  };
}
