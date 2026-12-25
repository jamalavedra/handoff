import { useEffect } from "react";
import { api } from "../lib";

// useWatch tells others you have a task or note open, for as long as you're really looking: a tab in
// the background doesn't count.
export function useWatch(tool: "watch_task" | "watch_note", id: string) {
  useEffect(() => {
    const send = (leave: boolean) => void api.tool(tool, { id, leave }).catch(() => {});
    const beat = () => { if (!document.hidden) send(false); };
    const onVisible = () => send(document.hidden);
    beat();
    const timer = setInterval(beat, 15000);
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      clearInterval(timer);
      document.removeEventListener("visibilitychange", onVisible);
      send(true);
    };
  }, [tool, id]);
}
