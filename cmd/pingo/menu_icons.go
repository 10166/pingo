package main

import (
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type menuIconSet struct {
	capture  *mygo.MenuIcon
	pin      *mygo.MenuIcon
	ocr      *mygo.MenuIcon
	scroll   *mygo.MenuIcon
	timer    *mygo.MenuIcon
	repeat   *mygo.MenuIcon
	layers   *mygo.MenuIcon
	eye      *mygo.MenuIcon
	pointer  *mygo.MenuIcon
	closeAll *mygo.MenuIcon
	history  *mygo.MenuIcon
	settings *mygo.MenuIcon
	update   *mygo.MenuIcon
	info     *mygo.MenuIcon
	quit     *mygo.MenuIcon
}

var (
	menuIconsOnce sync.Once
	cachedIcons   *menuIconSet
)

func loadMenuIcons() *menuIconSet {
	menuIconsOnce.Do(func() {
		cachedIcons = &menuIconSet{
			capture:  svgTemplateIcon(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="#000000" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M2.5 5V3.2A.7.7 0 0 1 3.2 2.5H5"/><path d="M11 2.5h1.8a.7.7 0 0 1 .7.7V5"/><path d="M13.5 11v1.8a.7.7 0 0 1-.7.7H11"/><path d="M5 13.5H3.2a.7.7 0 0 1-.7-.7V11"/><circle cx="8" cy="8" r="2.1"/></svg>`),
			pin:      svgTemplateIcon(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="#000000" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M9.8 2.4l3.8 3.8-1.1 1.1-1-.3-2.6 2.6.2 2-1.2 1.2L5.6 10.5 2.5 13.5"/><path d="M5.5 10.4L3.2 8.1l1.2-1.2 2 .2 2.6-2.6-.3-1 1.1-1.1"/></svg>`),
			ocr:      svgTemplateIcon(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="#000000" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M2.5 5V3.2A.7.7 0 0 1 3.2 2.5H5"/><path d="M11 2.5h1.8a.7.7 0 0 1 .7.7V5"/><path d="M13.5 11v1.8a.7.7 0 0 1-.7.7H11"/><path d="M5 13.5H3.2a.7.7 0 0 1-.7-.7V11"/><path d="M5.2 6h5.6"/><path d="M8 6v4.6"/></svg>`),
			scroll:   svgTemplateIcon(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="#000000" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><rect x="3.5" y="2.2" width="9" height="11.6" rx="2"/><path d="M8 5.2v5.6"/><path d="M6.2 9.2L8 11l1.8-1.8"/></svg>`),
			timer:    svgTemplateIcon(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="#000000" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="9" r="4.8"/><path d="M6.2 2h3.6"/><path d="M8 9V6.6"/><path d="M8 9l1.8 1.2"/></svg>`),
			repeat:   svgTemplateIcon(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="#000000" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M12.5 5.8A4.8 4.8 0 0 0 3.7 6"/><path d="M3.5 3.3v2.9h2.9"/><path d="M3.5 10.2a4.8 4.8 0 0 0 8.8-.2"/><path d="M12.5 12.7V9.8H9.6"/></svg>`),
			layers:   svgTemplateIcon(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="#000000" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M8 2.4L13.5 5.4 8 8.4 2.5 5.4 8 2.4z"/><path d="M2.5 8.2L8 11.2l5.5-3"/><path d="M2.5 11L8 14l5.5-3"/></svg>`),
			eye:      svgTemplateIcon(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="#000000" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M1.8 8s2.3-4.2 6.2-4.2S14.2 8 14.2 8s-2.3 4.2-6.2 4.2S1.8 8 1.8 8z"/><circle cx="8" cy="8" r="1.8"/></svg>`),
			pointer:  svgTemplateIcon(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="#000000" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M3.5 2.5l4.2 10.5 1.7-3.8 3.8-1.7L3.5 2.5z"/><path d="M9.6 9.6l3.4 3.4"/></svg>`),
			closeAll: svgTemplateIcon(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="#000000" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="5.5"/><path d="M6 6l4 4"/><path d="M10 6l-4 4"/></svg>`),
			history:  svgTemplateIcon(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="#000000" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="5.5"/><path d="M8 4.8V8l2.2 1.4"/></svg>`),
			settings: svgTemplateIcon(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="#000000" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="2.2"/><path d="M8 2.2v1.3"/><path d="M8 12.5v1.3"/><path d="M2.2 8h1.3"/><path d="M12.5 8h1.3"/><path d="M3.9 3.9l.9.9"/><path d="M11.2 11.2l.9.9"/><path d="M12.1 3.9l-.9.9"/><path d="M4.8 11.2l-.9.9"/></svg>`),
			update:   svgTemplateIcon(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="#000000" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M13 7.5A5 5 0 0 0 3.7 5.6"/><path d="M3.5 3v2.8h2.8"/><path d="M3 8.5a5 5 0 0 0 9.3 1.9"/><path d="M12.5 13v-2.8H9.7"/></svg>`),
			info:     svgTemplateIcon(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="#000000" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="5.5"/><path d="M8 7.5v3.3"/><circle cx="8" cy="5.2" r="0.6" fill="#000000" stroke="none"/></svg>`),
			quit:     svgTemplateIcon(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="#000000" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M8 2.4v4.8"/><path d="M4.5 4.2a5.2 5.2 0 1 0 7 0"/></svg>`),
		}
	})
	return cachedIcons
}

func svgTemplateIcon(raw string) *mygo.MenuIcon {
	s, err := ui.ParseSVG([]byte(raw))
	if err != nil {
		return nil
	}
	ic, err := mygo.NewMenuIconSVG(s, true)
	if err != nil {
		return nil
	}
	return ic
}
