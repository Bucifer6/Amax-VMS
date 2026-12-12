#ifndef RUNNER_FILE_DIALOG_H_
#define RUNNER_FILE_DIALOG_H_

#include <flutter/binary_messenger.h>
#include <flutter/encodable_value.h>
#include <flutter/method_channel.h>
#include <windows.h>

#include <atomic>
#include <memory>

// The "amax/file_dialog" channel: Windows open and save dialogs shown on
// a thread of their own, so the app's main thread (which also runs Dart)
// keeps going while the dialog is open. file_selector shows the dialog on
// the main thread, and that froze the whole app on a real Windows PC.
class FileDialogChannel {
 public:
  // Posted to the owner window when a dialog closes; lparam is the
  // finished request.
  static constexpr UINT kDoneMessage = WM_APP + 0x41;

  FileDialogChannel(flutter::BinaryMessenger* messenger, HWND owner);
  ~FileDialogChannel();

  // Call from the owner's window procedure; true when it was ours.
  bool HandleMessage(UINT message, WPARAM wparam, LPARAM lparam);

 private:
  void OnCall(
      const flutter::MethodCall<flutter::EncodableValue>& call,
      std::unique_ptr<flutter::MethodResult<flutter::EncodableValue>> result);

  std::unique_ptr<flutter::MethodChannel<flutter::EncodableValue>> channel_;
  HWND owner_;
  std::atomic<bool> open_{false};
};

#endif  // RUNNER_FILE_DIALOG_H_
