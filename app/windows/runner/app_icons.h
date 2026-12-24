#ifndef RUNNER_APP_ICONS_H_
#define RUNNER_APP_ICONS_H_

#include <flutter/encodable_value.h>
#include <flutter/method_result.h>
#include <windows.h>

#include <condition_variable>
#include <deque>
#include <map>
#include <memory>
#include <mutex>
#include <string>
#include <vector>

// Loads app icons on its own thread, because Windows can need a second for one.
class AppIcons {
 public:
  using Result =
      std::unique_ptr<flutter::MethodResult<flutter::EncodableValue>>;

  // Posts |message| to |window| when icons are ready for Deliver().
  AppIcons(HWND window, UINT message);
  ~AppIcons();

  // |path| is a program, the name of a running one, or an item in
  // shell:AppsFolder. The result is a PNG, or null without an icon.
  void Load(std::wstring path, Result result);

  // Answers the finished requests. Flutter wants that on the window's thread.
  void Deliver();

 private:
  struct Shared;
  std::shared_ptr<Shared> shared_;
  std::map<int, Result> waiting_;
  int next_id_ = 0;
};

#endif  // RUNNER_APP_ICONS_H_
