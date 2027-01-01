/** Gives `crypto` a `randomUUID` where the browser has none, which is every page that is
 *  neither HTTPS nor localhost. `@cplieger/sse` names each tab with one. */
export function provideRandomUUID(): void {
  const c = crypto as Partial<Crypto> & Pick<Crypto, "getRandomValues">;
  c.randomUUID ??= () => {
    const b = c.getRandomValues(new Uint8Array(16));
    b[6] = ((b[6] ?? 0) & 0x0f) | 0x40; // version 4
    b[8] = ((b[8] ?? 0) & 0x3f) | 0x80; // variant 1 of RFC 9562
    const hex = Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
    return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
  };
}
