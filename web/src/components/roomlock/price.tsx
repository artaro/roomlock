import { formatTHB } from "@/lib/money";
export function Price({
  amount,
  className,
}: {
  amount: string;
  className?: string;
}) {
  return <span className={className}>{formatTHB(amount)}</span>;
}
