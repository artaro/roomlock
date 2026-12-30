# 016: Experiments in the product, learning notes

The contract is [spec 016](../specs/016-experiments-in-the-product.md). This file explains the ideas behind it. The statistics are in [015's notes](015-experiment-service.md).

## Concepts

**Where a visitor's ID comes from.** Most visitors never sign in, so the site gives each browser a random ID in a cookie. Random matters: it says nothing about the person, and it can't be guessed. The server sets it as `HttpOnly`, so no script in the page can read it. [MDN: Using HTTP cookies](https://developer.mozilla.org/en-US/docs/Web/HTTP/Guides/Cookies).

**Why the server picks the variant.** Many A/B tools run in the browser: the page loads with the old design, and a script then swaps in the new one. The visitor sees the price change, which is called flicker, and flicker itself can lower bookings. Then you measure the tool and not the design. If the server knows the variant before it writes the HTML, there is nothing to swap. In Next.js, a page can't set a cookie while it renders, so the ID has to exist before that. Middleware is code that runs in front of the page, and it can do both. [Next.js: Middleware](https://nextjs.org/docs/15/app/building-your-application/routing/middleware).

**Rendered isn't seen.** On a phone, the first room price is more than a screen below the top. A visitor who leaves after the photo was sent the price and never saw it. Counting them adds people who can't have been influenced. The browser can tell us when an element is on the screen with an `IntersectionObserver`, without listening to every scroll. [MDN: Intersection Observer API](https://developer.mozilla.org/en-US/docs/Web/API/Intersection_Observer_API).

**The design must not change who is counted.** Suppose the new design puts the price 20 pixels lower. A few more of its visitors leave before they reach it, so they aren't counted, and those who remain are the more patient ones. Now the groups differ in more than the design. This is one way to get a sample ratio mismatch. The fix is dull and works: the old design reserves an invisible line where the new one has text, so both take exactly the same space at every screen width.

**An honest treatment.** An experiment can find that a misleading design sells more. So decide first whether you would keep the design if it won. A small total under a big price per night can make a stay look cheaper than it is, and the US rule on hidden fees wants the total to be the most prominent price for hotels. We test an extra piece of information instead.

**An experiment is code plus a switch.** The two designs are in the code. The database row only says "compare them now". This is why the admin can start and stop an experiment without a deploy, but can't invent one.

**Showing a result without overselling it.** People remember the headline and not the interval. So the headline comes only from the verdict that was planned before the start. Before that, the page shows how many visitors are still missing and no variant's bookings, because a number that is on the screen will be used. "No clear difference" gets as much space as a win. The difference is in points (6.8% to 9.2% is 2.4 points), because "35% better" is the same fact in louder words.

## Interview notes

Written when the spec is Done.

## Further reading

- [FTC: Rule on Unfair or Deceptive Fees, questions and answers](https://www.ftc.gov/business-guidance/resources/rule-unfair-or-deceptive-fees-frequently-asked-questions): what "total price" means for hotels in the US.
- [Next.js: Server Actions](https://nextjs.org/docs/app/guides/server-actions): why they run one after another, which is why the exposure isn't one.
