// The ?state= value of a mockup page (005 R8): exact and case-sensitive; a
// repeated parameter uses its first value; anything else is the default.
export type SearchParams = Promise<
  Record<string, string | string[] | undefined>
>;

export async function mockupState<S extends string>(
  searchParams: SearchParams,
  states: readonly S[]
): Promise<S> {
  const raw = (await searchParams).state;
  const value = Array.isArray(raw) ? raw[0] : raw;
  return (states as readonly string[]).includes(value ?? "")
    ? (value as S)
    : states[0];
}
