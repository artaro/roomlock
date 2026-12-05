// THB from the API's 2-decimal money strings, without floating point (R11).
const MONEY = /^[0-9]+\.[0-9]{2}$/;

export function formatTHB(amount: string): string {
  if (!MONEY.test(amount)) {
    console.warn("formatTHB: not a 2-decimal amount", amount);
    return "—";
  }
  const [int, dec] = amount.split(".");
  const grouped = int.replace(/\B(?=(\d{3})+(?!\d))/g, ",");
  return dec === "00" ? `฿${grouped}` : `฿${grouped}.${dec}`;
}
