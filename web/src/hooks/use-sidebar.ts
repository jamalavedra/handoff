import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { api, type Project } from "../lib";
import { plainLayout, type SidebarLayout } from "../sidebar";

const key = ["sidebar"];

// useSidebar is this member's sidebar layout, the same on all their devices. edit changes it at once
// and saves it; changes save one after another, so the last one made is the one that stays.
export function useSidebar() {
  const qc = useQueryClient();
  const q = useQuery({ queryKey: key, queryFn: () => api.tool<SidebarLayout>("get_sidebar") });
  const projects = useQuery({ queryKey: ["projects"], queryFn: () => api.tool<{ projects: Project[] }>("list_projects") }).data?.projects ?? [];
  const save = useMutation({
    mutationKey: key,
    scope: { id: "sidebar" },
    mutationFn: (l: SidebarLayout) => api.tool("set_sidebar", l),
    onError: (e) => toast.error(e instanceof Error ? e.message : String(e)),
    onSettled: () => {
      if (qc.isMutating({ mutationKey: key }) > 1) return;
      qc.invalidateQueries({ queryKey: key });
      qc.invalidateQueries({ queryKey: ["projects"] }); // listed in the sidebar's order
    },
  });
  const edit = (fn: (l: SidebarLayout) => SidebarLayout) => {
    const now = qc.getQueryData<SidebarLayout>(key);
    if (!now) return; // still loading: a layout made from nothing would replace the real one
    const next = fn(now);
    if (next === now) return;
    void qc.cancelQueries({ queryKey: key });
    qc.setQueryData(key, next);
    save.mutate(next);
  };
  return { layout: q.data ?? plainLayout(projects), projects, edit };
}
