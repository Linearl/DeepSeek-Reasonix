import type { TranscriptRecord } from "./transcriptRecord";
import type { Item } from "./useController";

export interface SearchSession {
  // Opaque identity detects recreation without pinning the old transcript in memory.
  readonly searchIdentity: object;
  generation: number;
  hasOlder: boolean;
  nextCursor: string;
  byId: Map<string, TranscriptRecord>;
  /** Result record id to the assistant record that claimed it. */
  consumedBy: Map<string, string>;
  /** Items projected from each record. Consumed records have no items of their own. */
  contributions: Map<string, Item[]>;
}

export function earlierPositionOf(session?: SearchSession, entryId?: string) {
  if (!session) return undefined;
  const record = entryId ? session.byId.get(entryId) : undefined;
  const owner = record && (session.consumedBy.get(record.entryId) ?? record.entryId);
  return {
    identity: session.searchIdentity,
    generation: session.generation,
    cursor: session.hasOlder ? session.nextCursor : "",
    turn: record?.turn,
    itemIds: owner ? session.contributions.get(owner)?.map(item => item.id) : undefined,
  };
}
