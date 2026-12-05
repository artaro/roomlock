export function formatTHB(s: string): string {
  if (!/^[0-9]+\.[0-9]{2}$/.test(s)) { console.warn("formatTHB: bad amount", s); return "—"; }
  const [int, dec] = s.split(".");
  const grouped = int.replace(/\B(?=(\d{3})+(?!\d))/g, ",");
  return dec === "00" ? `฿${grouped}` : `฿${grouped}.${dec}`;
}
