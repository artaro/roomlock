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

"I had an experiment service, but nothing on the site used it. So I ran the first real test: does an average price per night under the total make more people book?

"The interesting part is everything that can bias the answer before the statistics start. The server picks the variant before it writes the HTML, so nobody sees the price change. A visitor counts only once a price has been on their screen, because someone who never scrolled that far can't have been influenced. And both variants take exactly the same space, or one of them would push its price down and lose its less patient visitors.

"I also chose not to test the design that might win by more. A big price per night with a small total can make a stay look cheaper than it is, and US rules want the total to be the most prominent price for hotels. I only test what I would keep.

"The admin page has one headline. Until the planned visitors have come and had time to book, it says 'No result yet' and shows no variant's bookings. The experiment is ready to start, but my site has few visitors, so I don't have a result to quote, and I say so."

**Questions to expect**

- **Why not pick the variant in the browser?** The page would load with one price and swap it. Visitors see that, and the flicker itself can change what they do.
- **How do you know that both layouts are the same?** The control has the third line too, invisible. A test compares the position and size of every room at seven widths. My first design passed at a phone's and a laptop's width and failed at 820 px.
- **What stops someone from faking visitors?** Not everything. Bots that say what they are get no ID, and one address can add 20 visitors at once and then one every 5 minutes. An attacker with many addresses could still do it. The limit doesn't know the variant, so it can't favour one.
- **Several tabs on the first visit?** Each response makes its own ID and the browser keeps the last. The server records an exposure only when the variant shown is the one that this visitor gets now, so the wrong tabs aren't counted.
- **What if the experiment API is slow?** The page waits at most 300 ms, then shows today's price and counts nobody. That limit doesn't depend on the variant.
- **Why is stopping early so final?** Because the reason to stop is often the number you just saw. A stop before the verdict means that there never is one.

## Further reading

- [FTC: Rule on Unfair or Deceptive Fees, questions and answers](https://www.ftc.gov/business-guidance/resources/rule-unfair-or-deceptive-fees-frequently-asked-questions): what "total price" means for hotels in the US.
- [Next.js: Server Actions](https://nextjs.org/docs/app/guides/server-actions): why they run one after another, which is why the exposure isn't one.
