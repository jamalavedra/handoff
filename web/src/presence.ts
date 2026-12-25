// Who is on a task or note: the ones looking at it now, then who opened it before, latest first.

import type { MemberRef } from "./lib";

export type Here = { member: MemberRef; typing?: boolean };
export type Viewed = { member: MemberRef; at: string };
export type Onlooker = { member: MemberRef; here: boolean; at?: string };

export function onlookers(here: Here[] = [], viewed: Viewed[] = []): Onlooker[] {
  const now = new Set(here.map((h) => h.member.id));
  return [
    ...here.map((h) => ({ member: h.member, here: true })),
    ...viewed.filter((v) => !now.has(v.member.id)).map((v) => ({ member: v.member, here: false, at: v.at })),
  ];
}
