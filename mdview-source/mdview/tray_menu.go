package main

type trayRect struct {
	left, top, right, bottom int32
}

type trayPopup struct {
	x, y        int32
	alignRight  bool
	alignBottom bool
}

func placeTrayPopup(anchor, work trayRect, gap int32) trayPopup {
	x := anchor.left + (anchor.right-anchor.left)/2
	y := anchor.top + (anchor.bottom-anchor.top)/2
	if work.left >= work.right || work.top >= work.bottom {
		return trayPopup{x: x, y: anchor.top - gap, alignRight: true, alignBottom: true}
	}
	alignRight := x >= work.left+(work.right-work.left)/2
	alignBottom := y >= work.top+(work.bottom-work.top)/2
	if alignBottom {
		y = anchor.top - gap
	} else {
		y = anchor.bottom + gap
	}
	marginX := min(gap, (work.right-work.left-1)/2)
	marginY := min(gap, (work.bottom-work.top-1)/2)
	return trayPopup{
		x:           max(work.left+marginX, min(x, work.right-1-marginX)),
		y:           max(work.top+marginY, min(y, work.bottom-1-marginY)),
		alignRight:  alignRight,
		alignBottom: alignBottom,
	}
}
