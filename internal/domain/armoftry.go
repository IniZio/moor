package domain

// ArmOfTry is the Try that holds an arm, the side of the Try the arm ran on, and the case it ran.
type ArmOfTry struct {
	Try  TryID
	Arm  TryArm
	Case string
}
