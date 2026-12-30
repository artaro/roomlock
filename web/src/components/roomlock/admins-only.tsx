import { ShieldAlert } from "lucide-react";
import Link from "next/link";

import { Button } from "@/components/ui/button";

import { EmptyState } from "./states";

/** What a signed-in guest sees on an admin page: the API answered 403 (spec 016 R10). */
export function AdminsOnly() {
  return (
    <EmptyState
      icon={ShieldAlert}
      level={1}
      title="This page is for admins."
      help="You're signed in with an account that can't open it."
      action={
        <Button variant="outline" asChild>
          <Link href="/">Back to search</Link>
        </Button>
      }
    />
  );
}
