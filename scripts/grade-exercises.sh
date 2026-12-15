#!/usr/bin/env bash
set -euo pipefail

mode="${1:-student}"
chapters=(
  "./exercises/00-overview/..."
  "./exercises/01-user-auth/..."
  "./exercises/02-payment-up/..."
  "./exercises/03-payment-down/..."
  "./exercises/04-payment-clearing/..."
  "./exercises/05-payment-settlement/..."
  "./exercises/07-product-search/..."
  "./exercises/08-product-search-hybrid/..."
  "./exercises/09-cart-to-order/..."
  "./exercises/12-inventory/..."
  "./exercises/16-promo-coupon/..."
  "./exercises/17-groupbuy/..."
  "./exercises/18-redpacket/..."
)
race_student_packages=(
  "./exercises/05-payment-settlement/05.03-concurrent-idempotent-settlement/problem"
  "./exercises/05-payment-settlement/05.04-refund-settlement-race/problem"
  "./exercises/12-inventory/12.01-atomic-reservation/problem"
  "./exercises/16-promo-coupon/16.02-budget-ledger/problem"
  "./exercises/16-promo-coupon/16.03-coupon-redeem/problem"
  "./exercises/17-groupbuy/17.01-join-last-seat/problem"
  "./exercises/17-groupbuy/17.02-escrow-clearing/problem"
  "./exercises/17-groupbuy/17.03-dissolve-refund/problem"
  "./exercises/18-redpacket/18.02-atomic-claim/problem"
  "./exercises/18-redpacket/18.03-orphan-repair/problem"
)
race_solution_packages=(
  "./exercises/05-payment-settlement/05.03-concurrent-idempotent-settlement/solution"
  "./exercises/05-payment-settlement/05.04-refund-settlement-race/solution"
  "./exercises/12-inventory/12.01-atomic-reservation/solution"
  "./exercises/16-promo-coupon/16.02-budget-ledger/solution"
  "./exercises/16-promo-coupon/16.03-coupon-redeem/solution"
  "./exercises/17-groupbuy/17.01-join-last-seat/solution"
  "./exercises/17-groupbuy/17.02-escrow-clearing/solution"
  "./exercises/17-groupbuy/17.03-dissolve-refund/solution"
  "./exercises/18-redpacket/18.02-atomic-claim/solution"
  "./exercises/18-redpacket/18.03-orphan-repair/solution"
)

case "$mode" in
  student)
    packages=()
    for chapter in "${chapters[@]}"; do packages+=("${chapter}/problem"); done
    go test -tags exercise "${packages[@]}"
	go test -race -tags exercise "${race_student_packages[@]}"
    ;;
  solution)
    packages=()
    for chapter in "${chapters[@]}"; do packages+=("${chapter}/solution"); done
    go test -tags exercise "${packages[@]}"
	go test -race -tags exercise "${race_solution_packages[@]}"
    ;;
  compile)
    packages=()
    for chapter in "${chapters[@]}"; do packages+=("${chapter}/problem" "${chapter}/solution"); done
    go test -run '^$' -tags exercise "${packages[@]}"
    ;;
  *)
    echo "usage: $0 {student|solution|compile}" >&2
    exit 2
    ;;
esac
