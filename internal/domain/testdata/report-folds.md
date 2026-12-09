# 2 of 3 confirmed · 1 blocked · not fully checked

- **Checked:** build `9c41e2d` against `main` · 9 Dec 2026 · 1st check
- **As:** shop owner Mr Wong, customer Amy Lau · demo shop with 12 products · Chrome

## What this change does

| # | Expected | Steps | Before (`main`) | After (this pull request) | Result |
|---|---|---|---|---|---|
| 57-A | A customer can save a product to a wish list | 1. Shop → **Kettles** → Steel kettle<br>2. **Save for later** | ![57-A before](shots/wishlist-3-before.png)<br>No **Save for later** button | ![57-A after](shots/wishlist-3-after.png)<br>"Saved", heart filled | ✅ Pass |
| 57-B | The wish list shows the saved product with its price | 1. **Account** → **Wish list** | ![57-B before](shots/wishlist-4-before.png)<br>"Page not found" | ![57-B after](shots/wishlist-4-after.png)<br>Steel kettle, $39, expected $39 | ✅ Pass |
| 57-C | A shop owner sees how many customers saved each product | 1. Shop admin → **Products** → Steel kettle | ![57-C before](shots/admin-products-6-before.png)<br>No saved count | ![57-C after](shots/admin-products-6-after.png)<br>No saved count, expected "Saved by 1" | ❌ **Fail** |

[🎬 57-C recording, 0:18](shots/admin-products-6.webm)

## Regression tests · 4 of 6 pass

| Area | Test | Steps | Before (`main`) | After (this pull request) | Result |
|---|---|---|---|---|---|
| Checkout | A customer pays for the cart | 1. Shop → **Cart** → **Checkout**<br>2. Type "4242 4242 4242 4242" into **Card number**<br>3. **Pay** | Not checked on main | Not run | ⚠️ **Blocked**<br>Needs: a test card account for the payment service |
| Wish list | A signed-out visitor is asked to sign in before saving (new) | 1. Shop → Steel kettle, signed out<br>2. **Save for later** | New test | ![Wish list](shots/wishlist-5-after.png)<br>Saves with no sign-in, expected the **Sign in** page | ❌ **Fail** |
| Products | The product page shows price and stock | 1. Shop → **Kettles** → Steel kettle | Same | ![Products](shots/products-2-after.png)<br>$39, "In stock", new **Save for later** button | ✅ Same, plus the new button |
| Cart | A product added to the cart shows in it | 1. Steel kettle → **Add to cart**<br>2. **Cart** | Same | ![Cart](shots/cart-1-after.png)<br>Steel kettle × 1, $39 | ✅ Same |

<details><summary>2 more, all the same before and after</summary>

| Area | Test | Steps | Before (`main`) | After (this pull request) | Result |
|---|---|---|---|---|---|
| Account | A customer signs in | 1. **Sign in** → type "amy@example.invalid" and the password<br>2. **Sign in** | Same | ![Account](shots/account-1-after.png)<br>"Hello, Amy" | ✅ Same |
| Search | A search finds a product by name | 1. Type "kettle" into **Search** | Same | ![Search](shots/search-1-after.png)<br>3 kettles | ✅ Same |

</details>

## Not covered

- Paying for an order, until the project has a test card account for the payment service
- Wish list e-mails, which this change does not send yet
- Browsers other than Chrome, and phone widths

[Technical log](log.md)
