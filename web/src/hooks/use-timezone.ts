import { useEffect } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { api, type Me } from "../lib";

export const deviceTimezone = () => Intl.DateTimeFormat().resolvedOptions().timeZone;

// useFirstTimezone saves the browser's timezone the first time someone signs in; automations run in it.
export function useFirstTimezone(me: Me) {
  const qc = useQueryClient();
  const missing = !!me.member && !me.member.timezone;
  useEffect(() => {
    // Without it, times are in UTC, so a failure only waits for the next visit.
    if (missing) api.tool("set_timezone", { timezone: deviceTimezone() }).then(() => qc.invalidateQueries({ queryKey: ["me"] }), () => {});
  }, [missing, qc]);
}
