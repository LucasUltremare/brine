import { useCallback, useEffect, useState } from "react";
import { api, type Account } from "./api";
import { useFeedEvent } from "./feed";

/** Accounts from the server, kept current by `accounts.changed` events. */
export function useAccounts(onError?: (m: string) => void): Account[] | null {
  const [list, setList] = useState<Account[] | null>(null);
  useEffect(() => {
    api
      .accounts()
      .then(setList)
      .catch((e: Error) => onError?.(e.message));
  }, [onError]);
  useFeedEvent(
    "accounts.changed",
    useCallback((d: unknown) => setList(d as Account[]), []),
  );
  return list;
}
