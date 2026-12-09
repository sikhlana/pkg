# Ordered middleware

[log/README.md](../log/README.md), [http/httpserver/README.md](../http/httpserver/README.md) and [http/httpclient/README.md](../http/httpclient/README.md) say how to register middleware. This page says why all three order it the same way: the order lives on the middleware, the app can override it, ties are allowed and nil means off. The constitution in [openspec/config.yaml](../openspec/config.yaml) makes the same shape the rule for any group whose members run in order. What's specific to each chain is in [log.md](log.md) and [http.md](http.md).

## Registration order means nothing

Both modules collect their middleware from an fx value group, and dig doesn't guarantee the order of a group's members: it shuffles them on purpose, so nothing comes to rely on registration order. Whatever decides the order has to travel with each member.

## The order lives on the middleware, and the app can override it

A middleware that cares where it runs declares `Order() int`; lower runs first, nearest the caller. One that doesn't counts as 0. The author knows the sensible default (a sampler belongs before an attribute injector, recovery belongs outermost), so the default sits with the code, and a module can export middleware that lands in the right place without the app knowing its number.

The app knows the whole composition, so it has the last word: `Ordered(n, m)` runs `m` at `n`, replacing whatever `m` declares. That covers middleware the app didn't write, a function adapted without an order, and the rare composition where an author's default is wrong. `Ordered` of an `Ordered` replaces the inner order rather than wrapping it, so a value is never more than one wrapper deep.

An order given only at registration was the other candidate, and `log` used it first. It makes the app pick every number, even for middleware whose place is obvious to its author, and authors ended up shipping a suggested-order constant beside their middleware anyway: an author default with extra steps.

## Equal orders don't fail startup

Middleware with equal orders run in an unspecified relative order, which can change from one start to the next. Most middleware doesn't care where it sits, and failing on every tie would force an order onto all of it. A tie-break by type name would hide the shuffle without making the order mean anything. Middleware passed in one slice, outside fx, keeps its given order between equal orders, since a stable sort costs nothing there; across a group nothing can be promised. Codecs take the same order shape but fail on a tie between overlapping claims, since there a tie picks which codec handles a body: see [http.md](http.md#every-codec-comes-through-the-group-in-a-chain-by-order).

## Nil means off

A nil middleware, a nil pointer, func, map, slice or channel behind one, or either wrapped by `Ordered`, is left out when the chain is built. Conditional middleware is common, and its condition usually comes from config known only inside a constructor, after the app has decided which constructors to list. fx keeps a nil in a group rather than dropping it, so without the filter it would fail on every request or record. Failing startup on a nil makes "off" impossible to say without a pass-through middleware, which costs a hop each time and hides the intent. The check uses `reflect`, once, when the chain is built.

## Every net/http decorator has one shape

A decorator, a function that takes an `http.Handler` or an `http.RoundTripper` (the next one) and returns one wrapping it, returns a small unexported struct implementing `ServeHTTP` or `RoundTrip` with pointer receivers, never a closure in `http.HandlerFunc` or a func adapter. One shape means a reader finds every wrapper's state in named fields and its behaviour in one method, a stack trace names the wrapper's type rather than an anonymous `func1`, and a reviewer doesn't weigh two equivalent forms in each change. httpserver's `clientAddress`, `untrusted` and `link`, and httpclient's `link`, follow it. A function that builds a handler of its own and wraps nothing, such as httphealth's readiness handler, isn't a decorator, so its `http.HandlerFunc` closure stays. An exported adapter type a module offers consumers, such as `httpserver.MiddlewareFunc`, is the `http.HandlerFunc` of its own interface, not a decorator, so it stays.

Echo middleware is exempt. `echo.MiddlewareFunc` is a func type with no interface form, so httprouter's middleware can only return closures. Wrapping each in a struct with a method value would add a type per middleware and still hand Echo a func.

## One rule, not one module

A shared middleware module was considered first, since both chains sort by order and fold into a chain. It doesn't pay. Go generics can't abstract over the two call shapes, `(ctx, r, next)` and `(w, r, next)`, so each module would still write its own link, and what's left to share is a stable sort and a fold. In exchange, both modules would depend on a third and release after it, and log's middleware would lose its standard-library-only signature. So the shape is a rule in the constitution, and each module keeps its few lines, the reflection nil check included. httpclient, which came later with a third call shape, `(r, next)`, copies them the same way. The full discussion is in the archived [align-middleware-ordering](../openspec/changes/archive/2026-10-20-align-middleware-ordering/design.md) change.
