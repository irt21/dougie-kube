import { useMutation, useQueryClient, useSuspenseQuery } from "@tanstack/react-query";
import { api } from "./api";

export const appsQuery = { queryKey: ["apps", "list"], queryFn: api.apps };

export const useApps = () => useSuspenseQuery(appsQuery).data;

/** Runs an action, then refreshes everything shown about apps. */
export function useAction(fn: () => Promise<unknown>) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSettled: () => client.invalidateQueries({ queryKey: ["apps"] }),
  });
}
