// THB from the API's 2-decimal money strings, without floating point (R11).
const MONEY = /^\d+\.\d{2}$/;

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
