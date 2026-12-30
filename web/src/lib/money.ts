// THB from the API's 2-decimal money strings, without floating point (R11).
const MONEY = /^\d+\.\d{2}$/;

/**
 * "฿4,167": a stay's total divided by its nights, rounded to whole baht with
 * halves up (spec 016 R3).
 */
export function averageTHB(total: string, nights: number): string {
  if (!MONEY.test(total)) return formatTHB(total);
  // In satang: total / (100 × nights) baht, plus a half, rounded down.
  const satang = BigInt(total.replace(".", ""));
  const perBaht = BigInt(100 * nights);
  const two = BigInt(2);
  return formatTHB(`${(two * satang + perBaht) / (two * perBaht)}.00`);
}

export function formatTHB(amount: string): string {
  if (!MONEY.test(amount)) {
    console.warn("formatTHB: not a 2-decimal amount", amount);
    return "—";
  }
  const [int, dec] = amount.split(".");
  // Groups of three from the right, without a backtracking regex.
  const head = int.length % 3 || 3;
  const groups = [int.slice(0, head)];
  for (let i = head; i < int.length; i += 3) groups.push(int.slice(i, i + 3));
  const grouped = groups.join(",");
  return dec === "00" ? `฿${grouped}` : `฿${grouped}.${dec}`;
}
