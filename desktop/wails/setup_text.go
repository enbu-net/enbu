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
		confirm: "Remove enbu from this computer?\n\nYour workspaces, device keys and settings stay on this computer, so reinstalling enbu picks up where you left off.",
		done:    "enbu was removed.\n\nYour workspaces, device keys and settings are still on this computer.",
		failed:  "Some of enbu could not be removed. Close enbu if it is running and try again from Settings > Apps.",
	},
	"ja": {
		title:   "enbu のアンインストール",
		confirm: "この PC から enbu を削除しますか?\n\nワークスペース、デバイスの鍵、設定はこの PC に残るので、入れ直せば続きから使えます。",
		done:    "enbu を削除しました。\n\nワークスペース、デバイスの鍵、設定はこの PC に残っています。",
		failed:  "enbu の一部を削除できませんでした。enbu が起動していれば閉じてから、[設定] > [アプリ] でもう一度試してください。",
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
