import type { CatalogDisc } from "@/api/types";
import { formatRuntimeMinutes } from "@/lib/mediaFormat";

// Not in the shared translation catalog yet.
export const CHOOSE_DISC_LABEL = "Choose Disc";

export function discTitle(disc: CatalogDisc): string {
  return disc.label ? `Disc ${disc.number}: ${disc.label}` : `Disc ${disc.number}`;
}

export function discDetail(disc: CatalogDisc): string {
  const parts: string[] = [];
  const minutes = Math.round((disc.duration_seconds ?? 0) / 60);
  if (minutes > 0) parts.push(formatRuntimeMinutes(minutes));
  const extras = disc.extra_count ?? 0;
  if (extras > 0) parts.push(extras === 1 ? "1 special feature" : `${extras} special features`);
  return parts.join(" · ");
}
