package main

import "strings"

// uninstallText is what the uninstall dialogs say. They show before any
// window, so the frontend's messages are out of reach; the two languages the
// frontend speaks are kept here.
type uninstallText struct {
	title, confirm, done, failed string
}

var uninstallTextsByLanguage = map[string]uninstallText{
	"en": {
		title:   "Uninstall enbu",
		confirm: "Uninstall enbu?",
		done:    "enbu was uninstalled.",
		failed:  "enbu could not be fully uninstalled. Close enbu and try again.",
	},
	"ja": {
		title:   "enbu のアンインストール",
		confirm: "enbu をアンインストールしますか?",
		done:    "enbu をアンインストールしました。",
		failed:  "enbu を削除しきれませんでした。enbu を閉じてからもう一度試してください。",
	},
}

// uninstallTexts picks the dialogs' language from a language tag such as
// "ja-jp", with English for any other.
func uninstallTexts(language string) uninstallText {
	base, _, _ := strings.Cut(strings.ToLower(language), "-")
	if text, ok := uninstallTextsByLanguage[base]; ok {
		return text
	}
	return uninstallTextsByLanguage["en"]
}
