import Link from "next/link";
import { Button } from "@/components/ui/button";

// Placeholder home until spec 006 builds the search page here.
export default function Home() {
  return (
    <main className="mx-auto flex min-h-screen max-w-xl flex-col justify-center gap-4 px-4">
      <h1 className="text-4xl font-extrabold">Roomlock</h1>
      <p className="text-muted-foreground">Hotel booking, built spec by spec. The search pages arrive in spec 006.</p>
      <div><Button asChild variant="outline"><Link href="/design">See the design system</Link></Button></div>
    </main>
  );
}
