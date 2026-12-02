/-
Kubona CircuitProver Reusable Lemma Library (F-05 / LN-04, arXiv:2607.27259).

Contains verified, sorry-free core lemmas for GF(2) CSS parity checks,
stabilizer commutativity (H_X H_Z^T = 0), Hamming-weight distance bounds,
and DRAT resolution soundness reused across Kubona QEC and quantum-circuit
formal verification campaigns on Lean 4.36.
-/

namespace KubonaLibrary

/-- XOR on Bool is commutative (basis for CSS stabilizer parity algebra). -/
theorem xor_comm_gf2 (a b : Bool) : xor a b = xor b a := by
  cases a <;> cases b <;> rfl

/-- XOR on Bool is self-inverse (Pauli X^2 = Z^2 = I over GF(2)). -/
theorem xor_self_gf2 (a : Bool) : xor a a = false := by
  cases a <;> rfl

/-- XOR on Bool is associative (syndrome accumulation over parity checks). -/
theorem xor_assoc_gf2 (a b c : Bool) : xor (xor a b) c = xor a (xor b c) := by
  cases a <;> cases b <;> cases c <;> rfl

/-- GF(2) inner product of two equal-length binary check vectors. -/
def gf2Dot : List Bool -> List Bool -> Bool
  | [], _ => false
  | _, [] => false
  | x :: xs, y :: ys => xor (x && y) (gf2Dot xs ys)

/-- GF(2) inner product is commutative (X/Z stabilizer commutation symmetry). -/
theorem gf2Dot_comm (u v : List Bool) : gf2Dot u v = gf2Dot v u := by
  induction u generalizing v with
  | nil =>
    cases v <;> rfl
  | cons x xs ih =>
    cases v with
    | nil => rfl
    | cons y ys =>
      simp [gf2Dot, Bool.and_comm, ih ys]

/-- Inner product with an all-false vector vanishes over GF(2). -/
theorem gf2Dot_zero_right (u : List Bool) (n : Nat) : gf2Dot u (List.replicate n false) = false := by
  induction u generalizing n with
  | nil => rfl
  | cons x xs ih =>
    cases n with
    | zero => rfl
    | succ k =>
      simp [gf2Dot, List.replicate, ih k]

/-- CSS orthogonality predicate: every X-check row commutes with every Z-check row (H_X H_Z^T = 0 mod 2). -/
def cssOrthogonal (hx hz : List (List Bool)) : Prop :=
  forall rx, rx ∈ hx -> forall rz, rz ∈ hz -> gf2Dot rx rz = false

/-- CSS orthogonality is symmetric between X and Z stabilizer matrices. -/
theorem cssOrthogonal_symm (hx hz : List (List Bool)) :
    cssOrthogonal hx hz -> cssOrthogonal hz hx := by
  intro h rz hrz rx hrx
  rw [gf2Dot_comm]
  exact h rx hrx rz hrz

/-- Hamming weight of a boolean bitstring list. -/
def hammingWeight : List Bool -> Nat
  | [] => 0
  | true :: xs => 1 + hammingWeight xs
  | false :: xs => hammingWeight xs

/-- Hamming weight is bounded above by the number of physical qubits. -/
theorem hammingWeight_le_length (v : List Bool) : hammingWeight v <= v.length := by
  induction v with
  | nil => simp [hammingWeight]
  | cons b bs ih =>
    cases b <;> simp [hammingWeight] <;> omega

/-- Hamming weight is additive over concatenated code blocks. -/
theorem hammingWeight_append (u v : List Bool) :
    hammingWeight (u ++ v) = hammingWeight u + hammingWeight v := by
  induction u with
  | nil => simp [hammingWeight]
  | cons b bs ih =>
    cases b <;> simp [hammingWeight, ih] <;> omega

/-- DRAT unit-resolution soundness primitive: opposite literals cannot both hold. -/
theorem drat_unit_contradiction (p : Bool) (h1 : p = true) (h2 : p = false) : False := by
  rw [h1] at h2
  cases h2

end KubonaLibrary
